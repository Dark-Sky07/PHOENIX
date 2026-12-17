package job

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Dark-Sky07/phoenix/internal/tuic"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/web/websocket"
)

var tuicJournalMu sync.Mutex

// tuicPollJournalVersion marks periodic batches written after the historical
// marker-only format. It is deliberately separate from the accounting payload:
// receipts bind exactly {id,deltas}, while this field describes the recovery
// protocol that owns the journal and marker lifecycle.
const tuicPollJournalVersion = 2

type tuicTrafficBatch struct {
	ID           string                    `json:"id"`
	Deltas       []tuic.ClientTrafficDelta `json:"deltas"`
	PollMarker   bool                      `json:"pollMarker,omitempty"`
	PollVersion  int                       `json:"pollVersion,omitempty"`
	ManualReview bool                      `json:"manualReview,omitempty"`
}

func tuicJournalDir() string { return service.TuicTrafficJournalDir() }

func syncJournalDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

// Accept existing legacy IDs without allowing them to escape the directory.
func validTuicBatchID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	return strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) == -1
}

func decodeTuicTrafficBatch(data []byte) (tuicTrafficBatch, error) {
	var batch tuicTrafficBatch
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&batch); err != nil {
		return tuicTrafficBatch{}, err
	}
	// Decode exactly one JSON object. A second value is never evidence emitted
	// by the journal writer and must not be ignored during recovery.
	if err := decoder.Decode(new(any)); err != io.EOF {
		if err == nil {
			return tuicTrafficBatch{}, fmt.Errorf("multiple JSON values")
		}
		return tuicTrafficBatch{}, err
	}
	return batch, nil
}

func verifyStoredTuicBatch(dir, name string, wanted tuicTrafficBatch) error {
	data, err := readXrayJournal(dir, name)
	if err != nil {
		return err
	}
	saved, err := decodeTuicTrafficBatch(data)
	if err != nil {
		return fmt.Errorf("invalid existing TUIC journal %q: %w", name, err)
	}
	if !reflect.DeepEqual(saved, wanted) {
		return fmt.Errorf("TUIC journal %q differs from retry payload; manual reconciliation required", name)
	}
	return nil
}

func storeTuicBatch(batch tuicTrafficBatch) (string, error) {
	if !validTuicBatchID(batch.ID) {
		return "", fmt.Errorf("invalid TUIC batch ID")
	}
	dir := tuicJournalDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := syncJournalDir(filepath.Dir(dir)); err != nil {
		return "", err
	}
	data, err := json.Marshal(batch)
	if err != nil {
		return "", err
	}
	if len(data) > maxXrayJournalBytes {
		return "", fmt.Errorf("TUIC batch exceeds journal size limit")
	}
	name := batch.ID + ".json"
	if batch.ManualReview {
		// Older binaries reject unknown entries instead of replaying a batch
		// whose ownership was never captured behind an allocation fence.
		name = batch.ID + ".manual"
	}
	path := filepath.Join(dir, name)
	if err := verifyStoredTuicBatch(dir, name, batch); err == nil {
		return path, syncJournalDir(dir)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	file, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return "", err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if _, err := file.Write(data); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	if err := os.Link(tmp, path); err != nil {
		if !os.IsExist(err) {
			return "", err
		}
		if err := verifyStoredTuicBatch(dir, name, batch); err != nil {
			return "", err
		}
	}
	// Once published, return the path even if cleanup or sync fails so the
	// caller does not also requeue the same deltas in memory.
	if err := os.Remove(tmp); err != nil {
		return path, err
	}
	return path, syncJournalDir(dir)
}

func (j *TuicJob) replayTuicJournal() error {
	entries, err := os.ReadDir(tuicJournalDir())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			return fmt.Errorf("unexpected TUIC journal entry %q; manual reconciliation required", entry.Name())
		}
		path := filepath.Join(tuicJournalDir(), entry.Name())
		data, err := readXrayJournal(tuicJournalDir(), entry.Name())
		if err != nil {
			return err
		}
		batch, err := decodeTuicTrafficBatch(data)
		if err != nil {
			return fmt.Errorf("TUIC journal %s: %w", entry.Name(), err)
		}
		if !validTuicBatchID(batch.ID) || batch.ID+".json" != entry.Name() {
			return fmt.Errorf("TUIC journal batch ID mismatch")
		}
		if batch.ManualReview {
			return fmt.Errorf("TUIC journal %s requires manual reconciliation", entry.Name())
		}
		if batch.PollMarker {
			if err := j.recoverTuicPeriodicJournal(batch); err != nil {
				return fmt.Errorf("recover TUIC periodic journal %s: %w", entry.Name(), err)
			}
			continue
		}
		for _, delta := range batch.Deltas {
			if delta.Up < 0 || delta.Down < 0 {
				return fmt.Errorf("TUIC journal %s has negative traffic", entry.Name())
			}
		}
		if err := j.inboundService.AddTuicTrafficBatch(batch.ID, batch.Deltas); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		if err := syncJournalDir(tuicJournalDir()); err != nil {
			return err
		}
	}
	return nil
}

// validateTuicPeriodicBatch rejects malformed periodic evidence before a
// receipt can make a later retry appear safe. All periodic writers have always
// used canonical UUIDs, unlike older shutdown journals whose IDs remain more
// permissive for backwards compatibility.
func validateTuicPeriodicBatch(batch tuicTrafficBatch) error {
	parsed, err := uuid.Parse(batch.ID)
	if err != nil || parsed.String() != batch.ID {
		return fmt.Errorf("TUIC periodic journal has invalid batch ID")
	}
	if batch.PollVersion != 0 && batch.PollVersion != tuicPollJournalVersion {
		return fmt.Errorf("TUIC periodic journal has unsupported recovery version %d; manual reconciliation required", batch.PollVersion)
	}
	for _, delta := range batch.Deltas {
		if delta.Up < 0 || delta.Down < 0 {
			return fmt.Errorf("TUIC periodic journal has negative traffic")
		}
		if (delta.Up != 0 || delta.Down != 0) && delta.TrafficID <= 0 {
			return fmt.Errorf("TUIC periodic journal sample lacks traffic identity; manual reconciliation required")
		}
	}
	return nil
}

// removeRecoveredTuicJournal removes a journal only after its exact payload is
// committed and quota enforcement has been attempted. The receipt remains in
// the database so a crash after this point is still idempotent.
func removeRecoveredTuicJournal(batch tuicTrafficBatch) error {
	path := filepath.Join(tuicJournalDir(), batch.ID+".json")
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("remove recovered TUIC journal: %w", err)
	}
	if err := syncJournalDir(tuicJournalDir()); err != nil {
		return fmt.Errorf("sync recovered TUIC journal removal: %w", err)
	}
	return nil
}

// recoverTuicPeriodicJournal replays a known periodic journal without losing
// bytes or charging the exact batch twice. The receipt is the atomic accounting
// proof: a matching receipt is already committed, while a missing receipt lets
// AddTuicTrafficBatch atomically establish the receipt and apply the retained
// deltas.
//
// A marker belonging to another interval always remains a global fence. An
// absent marker normally requires the matching receipt. The only compatibility
// exception is the historical marker-only journal format (PollVersion == 0):
// those writers always journaled before their atomic receipt transaction, so
// an absent receipt proves this exact retained batch was not committed. The
// newer explicit version never makes that inference, keeping future missing
// marker/receipt corruption fail-closed.
func (j *TuicJob) recoverTuicPeriodicJournal(batch tuicTrafficBatch) error {
	if sharedTuicPoll.batch != nil {
		return fmt.Errorf("another TUIC poll is pending")
	}
	if err := validateTuicPeriodicBatch(batch); err != nil {
		return err
	}
	unlock, err := service.LockResellerAllocationForXrayRecovery()
	if err != nil {
		return err
	}
	present, markerCount, err := service.InspectXrayPollMarker(batch.ID)
	if err != nil {
		unlock()
		return fmt.Errorf("inspect TUIC poll marker: %w", err)
	}
	if markerCount != 0 && (!present || markerCount != 1) {
		unlock()
		return fmt.Errorf("verify TUIC poll marker: another poll marker requires recovery before retry")
	}
	committed, err := service.InspectTuicTrafficBatchReceipt(batch.ID, batch.Deltas)
	if err != nil {
		unlock()
		return err
	}
	if present {
		// The marker pins this exact persisted sample. A missing receipt is an
		// uncommitted transaction, not a reason to drop the sample: the normal
		// idempotent commit path below writes its receipt and applies it once.
		sharedTuicPoll = tuicPollState{unlock: unlock, batch: &batch, committed: committed}
		_, _, disabled, err := collectAndCommitTuic(&sharedTuicPoll, nil, &j.inboundService)
		if disabled {
			websocket.BroadcastInvalidate(websocket.MessageTypeInbounds)
		}
		return err
	}
	if !committed {
		if batch.PollVersion != 0 {
			unlock()
			return fmt.Errorf("TUIC poll marker and receipt are both absent for current-format journal; manual reconciliation required")
		}
		// This is the production historical state: its old writer persisted the
		// exact JSON before attempting the receipt transaction. Receipt absence
		// therefore proves the transaction did not commit; use the same atomic
		// path rather than deleting evidence or guessing from client counters.
		if err := j.inboundService.AddTuicTrafficBatch(batch.ID, batch.Deltas); err != nil {
			unlock()
			return fmt.Errorf("commit historical TUIC periodic journal: %w", err)
		}
	}
	// Whether the receipt already existed or was just created above, accounting
	// is now durably idempotent. Preserve the journal if enforcement or removal
	// fails so the next attempt can prove the same payload again.
	_, disabled, err := j.inboundService.AddTraffic(nil, nil)
	if err != nil {
		unlock()
		return fmt.Errorf("enforce recovered TUIC quota: %w", err)
	}
	if err := removeRecoveredTuicJournal(batch); err != nil {
		unlock()
		return err
	}
	unlock()
	if disabled {
		websocket.BroadcastInvalidate(websocket.MessageTypeInbounds)
	}
	return nil
}

func (j *TuicJob) flushTuicJournal() error {
	tuicJournalMu.Lock()
	defer tuicJournalMu.Unlock()
	if sharedTuicPoll.batch != nil {
		if _, _, _, err := collectAndCommitTuic(&sharedTuicPoll, nil, &j.inboundService); err != nil {
			return fmt.Errorf("finish pending TUIC poll before shutdown: %w", err)
		}
	}
	manager := tuic.GetManager()
	_, deltas := manager.CollectAllTraffic()
	if len(deltas) > 0 {
		if path, err := storeTuicBatch(tuicTrafficBatch{ID: uuid.NewString(), Deltas: deltas}); err != nil {
			if path == "" {
				manager.RequeueClientTraffic(deltas)
			}
			return fmt.Errorf("persist TUIC shutdown journal: %w", err)
		}
	}
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = j.replayTuicJournal(); err == nil {
			return nil
		}
		if attempt < 2 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return fmt.Errorf("TUIC traffic retained in durable journal: %w", err)
}
