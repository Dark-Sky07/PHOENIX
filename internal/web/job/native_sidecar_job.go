package job

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/web/websocket"
	"github.com/Dark-Sky07/phoenix/internal/xray"
	"github.com/google/uuid"
)

// NativeSidecarJob is the sole owner of sing-box lifecycle reconciliation and
// its accounting cycle. Keeping those operations together prevents a mutation
// from stopping a sidecar between a poll and its durable journal.
type NativeSidecarJob struct {
	runMu          sync.Mutex
	inboundService service.InboundService
}

func NewNativeSidecarJob() *NativeSidecarJob { return new(NativeSidecarJob) }

var sharedNativeSidecarJob = NewNativeSidecarJob()

func SharedNativeSidecarJob() *NativeSidecarJob { return sharedNativeSidecarJob }

func (j *NativeSidecarJob) Run() {
	if !j.runMu.TryLock() {
		return
	}
	defer j.runMu.Unlock()
	if service.UpdateMaintenanceActive() {
		return
	}
	if err := j.replayNativeJournal(); err != nil {
		service.RecordNativeSidecarOperationalError(err)
		logger.Warning("native sidecar: recover traffic journal failed; reconciliation deferred:", err)
		return
	}
	if _, disabled, err := j.captureAndApply(); err != nil {
		service.RecordNativeSidecarOperationalError(err)
		logger.Warning("native sidecar: collect traffic failed; reconciliation deferred:", err)
		return
	} else if disabled {
		websocket.BroadcastInvalidate(websocket.MessageTypeInbounds)
	}
	instances, err := j.inboundService.DesiredNativeInstances()
	if err != nil {
		service.RecordNativeSidecarDesiredError(err)
		logger.Warning("native sidecar: load desired inbounds failed:", err)
		return
	}
	if err := service.ReconcileNativeSidecar(context.Background(), instances); err != nil {
		logger.Warning("native sidecar: reconcile failed:", err)
	}
}

// FlushBeforeStop captures the last interval before closing listeners. It is
// best-effort: a connection may still transfer data between the capture and
// process exit, so it is not an atomic byte/process barrier.
func (j *NativeSidecarJob) FlushBeforeStop() error {
	j.runMu.Lock()
	defer j.runMu.Unlock()
	if err := j.replayNativeJournal(); err != nil {
		return fmt.Errorf("replay native traffic journal: %w", err)
	}
	if _, _, err := j.captureAndApply(); err != nil {
		return fmt.Errorf("persist final native traffic: %w", err)
	}
	return service.StopNativeSidecar()
}

func (j *NativeSidecarJob) captureAndApply() (restart, disabled bool, resultErr error) {
	unlock, err := service.LockResellerAllocation()
	if err != nil {
		return false, false, err
	}
	defer unlock()

	id := uuid.NewString()
	if err := service.BeginXrayPoll(id); err != nil {
		return false, false, fmt.Errorf("create native traffic poll marker: %w", err)
	}
	finish := true
	defer func() {
		if finish {
			if err := service.FinishXrayPoll(id); err != nil && resultErr == nil {
				resultErr = fmt.Errorf("clear native traffic poll marker: %w", err)
			}
		}
	}()

	captured, err := service.CaptureNativeSidecarTraffic()
	if err != nil {
		return false, false, err
	}
	if len(captured.Inbounds) == 0 && len(captured.Clients) == 0 {
		return false, false, nil
	}
	identities, err := j.inboundService.CaptureXrayTrafficIdentities(captured.Clients)
	if err != nil {
		return false, false, fmt.Errorf("capture native traffic identity: %w", err)
	}
	batch := nativeTrafficBatch{ID: id, Traffic: captured.Inbounds, Clients: captured.Clients, Identities: identities}
	if err := storeNativeBatch(batch); err != nil {
		// The marker remains as a durable fence when the sidecar baseline has
		// advanced but evidence could not be made durable.
		finish = false
		return false, false, fmt.Errorf("journal native sidecar traffic: %w", err)
	}
	restart, disabled, err = j.inboundService.AddCheckedXrayTrafficBatchUnderAllocationLock(batch.ID, batch.Traffic, batch.Clients, batch.Identities)
	if err != nil {
		finish = false
		return restart, disabled, err
	}
	if err := removeNativeBatch(batch.ID); err != nil {
		// The retained evidence plus idempotency receipt lets recovery delete
		// it safely without charging the same bytes again.
		finish = false
		return restart, disabled, err
	}
	return restart, disabled, nil
}

type nativeTrafficBatch struct {
	ID         string                        `json:"id"`
	Traffic    []*xray.Traffic               `json:"traffic"`
	Clients    []*xray.ClientTraffic         `json:"clients"`
	Identities []service.XrayTrafficIdentity `json:"identities"`
}

func nativeJournalDir() string { return service.NativeTrafficJournalDir() }

func nativeJournalName(id string) string { return id + ".json" }

func storeNativeBatch(batch nativeTrafficBatch) error {
	if !validXrayBatchID(batch.ID) {
		return errors.New("invalid native traffic batch ID")
	}
	dir := nativeJournalDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := syncJournalDir(filepath.Dir(dir)); err != nil {
		return err
	}
	data, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	if len(data) > maxXrayJournalBytes {
		return errors.New("native traffic batch exceeds journal size limit")
	}
	var wanted nativeTrafficBatch
	if err := json.Unmarshal(data, &wanted); err != nil {
		return err
	}
	name := nativeJournalName(batch.ID)
	if err := verifyStoredNativeBatch(dir, name, wanted); err == nil {
		return syncJournalDir(dir)
	} else if !os.IsNotExist(err) {
		return err
	}
	file, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Link(temporary, filepath.Join(dir, name)); err != nil {
		if !os.IsExist(err) {
			return err
		}
		if err := verifyStoredNativeBatch(dir, name, wanted); err != nil {
			return err
		}
	}
	if err := os.Remove(temporary); err != nil {
		return err
	}
	return syncJournalDir(dir)
}

func verifyStoredNativeBatch(dir, name string, wanted nativeTrafficBatch) error {
	data, err := readXrayJournal(dir, name)
	if err != nil {
		return err
	}
	var saved nativeTrafficBatch
	if err := json.Unmarshal(data, &saved); err != nil {
		return fmt.Errorf("invalid native journal %q: %w", name, err)
	}
	if !reflect.DeepEqual(saved, wanted) {
		return fmt.Errorf("native journal %q differs from retry payload; manual reconciliation required", name)
	}
	return nil
}

func removeNativeBatch(id string) error {
	path := filepath.Join(nativeJournalDir(), nativeJournalName(id))
	if err := os.Remove(path); err != nil {
		return err
	}
	return syncJournalDir(nativeJournalDir())
}

func (j *NativeSidecarJob) replayNativeJournal() error {
	unlock, err := service.LockResellerAllocationForXrayRecovery()
	if err != nil {
		return err
	}
	defer unlock()
	entries, err := os.ReadDir(nativeJournalDir())
	if os.IsNotExist(err) {
		return service.RecoverCommittedXrayPollMarkers()
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			return fmt.Errorf("unexpected native traffic journal entry %q; manual reconciliation required", entry.Name())
		}
		data, err := readXrayJournal(nativeJournalDir(), entry.Name())
		if err != nil {
			return err
		}
		var batch nativeTrafficBatch
		if err := json.Unmarshal(data, &batch); err != nil {
			return fmt.Errorf("native traffic journal %s: %w", entry.Name(), err)
		}
		if !validXrayBatchID(batch.ID) || entry.Name() != nativeJournalName(batch.ID) || batch.Identities == nil {
			return errors.New("invalid native traffic journal batch")
		}
		if err := service.VerifyXrayPollMarker(batch.ID); err != nil {
			return fmt.Errorf("native traffic marker: %w", err)
		}
		_, _, err = j.inboundService.AddCheckedXrayTrafficBatchUnderAllocationLock(batch.ID, batch.Traffic, batch.Clients, batch.Identities)
		if err != nil {
			return err
		}
		if err := removeNativeBatch(batch.ID); err != nil {
			return err
		}
		if err := service.FinishXrayPoll(batch.ID); err != nil {
			return err
		}
	}
	return service.RecoverCommittedXrayPollMarkers()
}
