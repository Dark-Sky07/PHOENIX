package job

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/l2tp"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/web/service/outbound"
	"github.com/Dark-Sky07/phoenix/internal/web/websocket"
	"github.com/Dark-Sky07/phoenix/internal/xray"

	"github.com/google/uuid"
)

// XrayTrafficJob collects and processes traffic statistics from Xray, updating the database and optionally informing external APIs.
type XrayTrafficJob struct {
	runMu         sync.Mutex
	pending       *xrayTrafficBatch
	captureUnlock func()
	// OpenVPN has no durable daemon generation/baseline, so a journal left
	// across restart must never be automatically replayed as an Xray batch.
	manualPoll bool
	// L2TP hooks can be live or interrupted. Keep their poll marker across
	// retries so other panels cannot allocate against an unexamined interval.
	l2tpHookPollID  string
	l2tpRestorePoll bool
	settingService  service.SettingService
	xrayService     service.XrayService
	inboundService  service.InboundService
	outboundService outbound.OutboundService
}

// NewXrayTrafficJob creates a new traffic collection job instance.
func NewXrayTrafficJob() *XrayTrafficJob {
	return new(XrayTrafficJob)
}

// The production scheduler can be replaced during an in-process panel
// restart. Keep its pending batch, capture lock and poll serialization with
// the panel process rather than abandoning them with the old scheduler.
// This is not durable across a process crash; the journal remains necessary.
var sharedXrayTrafficJob = NewXrayTrafficJob()

func SharedXrayTrafficJob() *XrayTrafficJob { return sharedXrayTrafficJob }

// FlushBeforeStop retries pending batches and, if the managed core is still
// running, captures one final poll before orderly shutdown. It does not stop
// traffic during that poll, so bytes transferred afterwards can still be lost.
func (j *XrayTrafficJob) FlushBeforeStop() error {
	j.runMu.Lock()
	defer j.runMu.Unlock()
	apply := func() error {
		if j.pending == nil {
			return nil
		}
		if err := j.prepareXrayBatch(j.xrayService.GetXrayTraffic, j.inboundService.CaptureXrayTrafficIdentities); err != nil {
			return err
		}
		batch := j.pending
		restart, _, err := j.applyPending(func(b *xrayTrafficBatch) (bool, bool, error) {
			return j.applyJournaledXrayBatch(b)
		})
		if restart {
			j.xrayService.SetToNeedRestart()
		}
		if err != nil {
			return err
		}
		if err, restart := j.outboundService.AddTraffic(batch.traffic, batch.clients); err != nil {
			return fmt.Errorf("persist final outbound traffic: %w", err)
		} else if restart {
			j.xrayService.SetToNeedRestart()
		}
		return nil
	}
	if err := apply(); err != nil {
		return fmt.Errorf("flush pending Xray traffic: %w", err)
	}
	if err := j.replayXrayJournal(); err != nil {
		return fmt.Errorf("replay Xray traffic journal: %w", err)
	}
	if !j.xrayService.IsXrayRunning() {
		return nil
	}
	if err := j.prepareXrayBatch(j.xrayService.GetXrayTraffic, j.inboundService.CaptureXrayTrafficIdentities); err != nil {
		return fmt.Errorf("prepare final Xray traffic: %w", err)
	}
	if err := apply(); err != nil {
		return fmt.Errorf("flush final Xray traffic: %w", err)
	}
	return nil
}

// Run collects traffic statistics from Xray, updates the database, and pushes
// real-time updates over WebSocket using compact delta payloads — no REST
// fallback, scales to 10k–20k+ clients per inbound.
func (j *XrayTrafficJob) Run() {
	j.runOnce(j.run)
}

// A poll and its database writes must remain ordered. Cron can invoke Run
// again while a slow poll is still persisting its previous delta; skip that
// tick rather than advance the baseline and persist a later interval first.
func (j *XrayTrafficJob) runOnce(run func()) {
	if !j.runMu.TryLock() {
		return
	}
	defer j.runMu.Unlock()
	run()
}

type xrayTrafficBatch struct {
	id         string
	traffic    []*xray.Traffic
	clients    []*xray.ClientTraffic
	identities []service.XrayTrafficIdentity
	manual     bool
}

// applyPending keeps the same identity and counters on error, including an
// ambiguous commit. Call only while runMu is held.
func (j *XrayTrafficJob) applyPending(apply func(*xrayTrafficBatch) (bool, bool, error)) (bool, bool, error) {
	if j.pending == nil {
		return false, false, nil
	}
	restart, disabled, err := apply(j.pending)
	if err == nil {
		j.pending = nil
		if j.captureUnlock != nil {
			j.captureUnlock()
			j.captureUnlock = nil
		}
	}
	return restart, disabled, err
}

// Poll, identity capture, journal persistence and database application must
// be ordered with participating client and reseller mutations. After a poll
// advances the baseline, retain the batch and allocation lock until it has
// been durably journaled and applied. A durable but unapplied journal alone
// does not make the new usage visible to quota checks. This coordinates only
// participating paths; it cannot fence lost database sessions or make the
// runtime poll itself atomic.
func (j *XrayTrafficJob) prepareXrayBatch(
	poll func() ([]*xray.Traffic, []*xray.ClientTraffic, error),
	capture func([]*xray.ClientTraffic) ([]service.XrayTrafficIdentity, error),
) error {
	if j.l2tpRestorePoll {
		if j.captureUnlock == nil || j.l2tpHookPollID == "" {
			return errors.New("invalid uncertain L2TP poll marker state")
		}
		// The lock has been held continuously since the uncertain delete.
		if err := service.EnsureXrayPollMarker(j.l2tpHookPollID); err != nil {
			return fmt.Errorf("restore uncertain L2TP poll marker: %w", err)
		}
		j.l2tpRestorePoll = false
		j.captureUnlock()
		j.captureUnlock = nil
	}
	if j.pending == nil {
		id := j.l2tpHookPollID
		var unlock func()
		var err error
		if id != "" {
			unlock, err = service.LockResellerAllocationForXrayRecovery()
		} else {
			unlock, err = service.LockResellerAllocation()
		}
		if err != nil {
			return err
		}
		if id != "" {
			if err := service.VerifyExclusiveXrayPollMarker(id); err != nil {
				unlock()
				return fmt.Errorf("verify pending L2TP hook poll marker: %w", err)
			}
		} else {
			id = uuid.NewString()
			if err := service.BeginXrayPoll(id); err != nil {
				unlock()
				return fmt.Errorf("create Xray poll marker: %w", err)
			}
		}
		traffic, clients, err := poll()
		if err != nil {
			var hookPending *l2tp.HookPendingError
			if errors.As(err, &hookPending) {
				// Keep the same durable marker, but release the lock between
				// retries so other journal recovery can make progress.
				j.l2tpHookPollID = id
				unlock()
				return fmt.Errorf("L2TP hook pending; poll marker %s retained: %w", id, err)
			}
			wasHookRetry := j.l2tpHookPollID != ""
			// Other failures either get a durable incident or require manual
			// recovery. Do not retry this marker as though it were just live.
			j.l2tpHookPollID = ""
			var l2tpDecrease *l2tp.CounterDecrease
			var l2tpMissing *l2tp.SessionDisappeared
			var l2tpReadFailure *l2tp.SessionReadFailure
			isDecrease := errors.As(err, &l2tpDecrease)
			isMissing := errors.As(err, &l2tpMissing)
			isReadFailure := errors.As(err, &l2tpReadFailure)
			if isDecrease || isMissing || isReadFailure {
				// The baseline was not changed. Persist both local evidence and
				// the shared incident before removing the committed poll marker.
				var recordErr error
				if isDecrease {
					recordErr = service.RecordL2TPCounterDecreaseUnderAllocationLock(l2tpDecrease)
				} else if isMissing {
					recordErr = service.RecordL2TPSessionDisappearanceUnderAllocationLock(l2tpMissing)
				} else {
					recordErr = service.RecordL2TPSessionReadFailureUnderAllocationLock(l2tpReadFailure)
				}
				if recordErr != nil {
					unlock()
					return fmt.Errorf("L2TP counter incident; poll marker %s retained: %v; persist evidence: %w", id, err, recordErr)
				}
				clearErr := service.FinishXrayPoll(id)
				unlock()
				if clearErr != nil {
					return fmt.Errorf("L2TP counter incident: %v; clear poll marker: %w", err, clearErr)
				}
				return err
			}
			var decrease *xray.UserTrafficCounterDecrease
			var missing *xray.UserTrafficCounterMissing
			if errors.As(err, &decrease) || errors.As(err, &missing) {
				// The observation may have failed to persist in both the DB
				// incident and the local fallback. Keep the already-committed
				// poll marker as a cross-host barrier; it has no receipt and
				// requires manual evidence-based reconciliation.
				unlock()
				return fmt.Errorf("Xray counter incident; poll marker %s retained: %w", id, err)
			}
			// GetXrayTraffic does not advance its baseline on an error. If
			// clearing the marker fails, leave it to block future mutations.
			clearErr := service.FinishXrayPoll(id)
			if clearErr != nil && wasHookRetry {
				// A failed delete may have committed. Restore the fence while
				// still holding the lock, or keep that lock until restoration.
				j.l2tpHookPollID = id
				if restoreErr := service.EnsureXrayPollMarker(id); restoreErr != nil {
					j.l2tpRestorePoll = true
					j.captureUnlock = unlock
					return fmt.Errorf("L2TP poll marker delete uncertain: %v; restore marker: %w", clearErr, restoreErr)
				}
			}
			unlock()
			if clearErr != nil {
				return fmt.Errorf("Xray poll failed: %v; clear poll marker: %w", err, clearErr)
			}
			return err
		}
		j.pending = &xrayTrafficBatch{id: id, traffic: traffic, clients: clients, manual: j.manualPoll}
		j.l2tpHookPollID = ""
		j.captureUnlock = unlock
	}
	if j.pending.identities == nil {
		identities, err := capture(j.pending.clients)
		if err != nil {
			return fmt.Errorf("capture Xray traffic identity: %w", err)
		}
		if identities == nil {
			return fmt.Errorf("capture Xray traffic identity returned no snapshot")
		}
		j.pending.identities = identities
	}
	if j.captureUnlock != nil {
		// On failure keep the captured batch and the allocation lock. After
		// journaling the lock remains held until the batch is applied, so a
		// quota check cannot observe counters older than this snapshot.
		if err := storeXrayBatch(j.pending); err != nil {
			return fmt.Errorf("journal Xray traffic before application: %w", err)
		}
	}
	return nil
}

func (j *XrayTrafficJob) run() {
	// The shell updater creates this barrier before stopping the panel and only
	// removes it after a stable replacement API is confirmed. Usually we skip
	// the poll entirely: quota/expiry enforcement must not act on a replacement
	// interval. The sole exception is a recognized, dead updater hand-off with
	// no other evidence. One normal journaled poll can then prove the new core's
	// baseline and archive that stale marker; AddTraffic still sees the marker
	// during this poll and therefore keeps enforcement paused until it commits.
	maintenanceRecoveryPending := service.UpdateMaintenanceRecoveryPending()
	if service.UpdateMaintenanceActive() && !maintenanceRecoveryPending {
		return
	}
	// Never advance the in-memory baseline again while a previous batch is
	// uncommitted. The receipt makes an ambiguous commit safe to retry.
	if j.pending == nil {
		if err := j.replayXrayJournal(); err != nil {
			logger.Warning("recover Xray traffic journal failed:", err)
			// Accounting recovery must remain fail-closed, but a supported
			// connection-based online query is read-only and can still accurately
			// report an idle connected client while the journal is reviewed.
			j.refreshOnlinePresence(nil, nil)
			j.broadcastOnlineSnapshot()
			return
		}
		if !j.xrayService.IsXrayRunning() {
			j.refreshOnlinePresence(nil, nil)
			j.broadcastOnlineSnapshot()
			return
		}
	}
	if err := j.prepareXrayBatch(j.xrayService.GetXrayTraffic, j.inboundService.CaptureXrayTrafficIdentities); err != nil {
		logger.Warning("prepare Xray traffic batch failed; retaining capture lock when necessary:", err)
		var traffic []*xray.Traffic
		var clients []*xray.ClientTraffic
		if j.pending != nil {
			traffic = j.pending.traffic
			clients = j.pending.clients
		}
		// Do not make online presence depend on successfully accounting the
		// same interval. On older Xray cores this only prunes the previous
		// delta-derived set; on supported cores live connections remain visible.
		j.refreshOnlinePresence(traffic, clients)
		j.broadcastOnlineSnapshot()
		return
	}
	batch := j.pending
	needRestart0, clientsDisabled, err := j.applyPending(func(b *xrayTrafficBatch) (bool, bool, error) {
		return j.applyJournaledXrayBatch(b)
	})
	if err != nil {
		if needRestart0 {
			j.xrayService.SetToNeedRestart()
		}
		logger.Warning("add inbound traffic failed; retaining batch for retry:", err)
		// The runtime poll already produced this batch. Keep its accounting
		// journal/marker for retry, while separately publishing read-only online
		// state so an accounting incident cannot blank the clients list.
		j.refreshOnlinePresence(batch.traffic, batch.clients)
		j.broadcastOnlineSnapshot()
		return
	}
	traffics, clientTraffics := batch.traffic, batch.clients
	needRestart1 := j.addOutboundTrafficAndSettleRecoveredUpdateMaintenance(traffics, clientTraffics, maintenanceRecoveryPending)
	if clientsDisabled {
		restartOnDisable, settingErr := j.settingService.GetRestartXrayOnClientDisable()
		if settingErr != nil {
			logger.Warning("get RestartXrayOnClientDisable failed:", settingErr)
		}
		if restartOnDisable {
			if err := j.xrayService.RestartXray(true); err != nil {
				logger.Warning("restart xray after disabling clients failed:", err)
				j.xrayService.SetToNeedRestart()
			}
		}
		websocket.BroadcastInvalidate(websocket.MessageTypeInbounds)
	}
	if ExternalTrafficInformEnable, err := j.settingService.GetExternalTrafficInformEnable(); ExternalTrafficInformEnable {
		j.informTrafficToExternalAPI(traffics, clientTraffics)
	} else if err != nil {
		logger.Warning("get ExternalTrafficInformEnable failed:", err)
	}
	if needRestart0 || needRestart1 {
		j.xrayService.SetToNeedRestart()
	}

	j.refreshOnlinePresence(traffics, clientTraffics)

	if websocket.HasSubscribers(websocket.MessageTypeTraffic) {
		payload := j.onlineSnapshotPayload()
		payload["traffics"] = traffics
		payload["clientTraffics"] = clientTraffics
		websocket.BroadcastTraffic(payload)
	}

	if websocket.HasSubscribers(websocket.MessageTypeClientStats) {
		clientStatsPayload := map[string]any{}
		if stats, err := j.inboundService.GetAllClientTraffics(); err != nil {
			logger.Warning("get all client traffics for websocket failed:", err)
		} else if len(stats) > 0 {
			clientStatsPayload["clients"] = stats
		}
		if inboundSummary, err := j.inboundService.GetInboundsTrafficSummary(); err != nil {
			logger.Warning("get inbounds summary for websocket failed:", err)
		} else if len(inboundSummary) > 0 {
			clientStatsPayload["inbounds"] = inboundSummary
		}
		if len(clientStatsPayload) > 0 {
			websocket.BroadcastClientStats(clientStatsPayload)
		}
	}

	if websocket.HasSubscribers(websocket.MessageTypeOutbounds) {
		if updatedOutbounds, err := j.outboundService.GetOutboundsTraffic(); err == nil && updatedOutbounds != nil {
			websocket.BroadcastOutbounds(updatedOutbounds)
		} else if err != nil {
			logger.Warning("get all outbounds for websocket failed:", err)
		}
	}
}

// addOutboundTrafficAndSettleRecoveredUpdateMaintenance preserves the update
// barrier until every portion of the candidate replacement-core poll has been
// persisted. Inbound/client traffic is committed before this method runs; the
// marker cannot be archived while the outbound accounting transaction is still
// retryable or has failed.
func (j *XrayTrafficJob) addOutboundTrafficAndSettleRecoveredUpdateMaintenance(traffics []*xray.Traffic, clientTraffics []*xray.ClientTraffic, maintenanceRecoveryPending bool) bool {
	err, needRestart := j.outboundService.AddTraffic(traffics, clientTraffics)
	if err != nil {
		logger.Warning("add outbound traffic failed; recovered update maintenance remains active:", err)
		return needRestart
	}
	if !maintenanceRecoveryPending {
		return needRestart
	}
	if settled, settleErr := service.ArchiveRecoveredUpdateMaintenance(); settleErr != nil {
		logger.Warning("archive recovered update maintenance marker failed; accounting remains paused:", settleErr)
	} else if settled {
		logger.Info("archived a stale update maintenance marker after a successful replacement-core traffic poll")
	}
	return needRestart
}

// refreshOnlinePresence updates the local view independently of whether the
// sampled traffic batch could be committed. The traffic paths remain fully
// fail-closed: this function neither writes usage nor removes accounting
// evidence. On a core that supports GetUsersStats it observes current
// connections, so an idle-but-connected client survives a blocked accounting
// retry. On older cores it has no live source and only lets the existing
// delta-based grace window age out, avoiding a false "online" claim.
func onlineEmailsFromDeltas(clientTraffics []*xray.ClientTraffic) ([]string, map[string]bool) {
	activeEmails := make([]string, 0, len(clientTraffics))
	deltaActive := make(map[string]bool, len(clientTraffics))
	for _, ct := range clientTraffics {
		if ct != nil && ct.Email != "" && ct.Up+ct.Down > 0 {
			activeEmails = append(activeEmails, ct.Email)
			deltaActive[ct.Email] = true
		}
	}
	return activeEmails, deltaActive
}

// mergeLiveOnlineEmails retains the byte-delta signal while adding users that
// are alive according to Xray's connection map. It returns the latter subset
// separately because only those need a last_online update.
func mergeLiveOnlineEmails(activeEmails []string, deltaActive map[string]bool, onlineUsers []xray.OnlineUser) ([]string, []string) {
	liveOnly := make([]string, 0, len(onlineUsers))
	for _, user := range onlineUsers {
		if user.Email == "" || deltaActive[user.Email] {
			continue
		}
		deltaActive[user.Email] = true
		activeEmails = append(activeEmails, user.Email)
		liveOnly = append(liveOnly, user.Email)
	}
	return activeEmails, liveOnly
}

func (j *XrayTrafficJob) refreshOnlinePresence(traffics []*xray.Traffic, clientTraffics []*xray.ClientTraffic) {
	activeEmails, deltaActive := onlineEmailsFromDeltas(clientTraffics)
	var liveOnly []string
	liveUsersObserved := false

	// Union connection-based onlines with delta activity. Delta activity still
	// catches a short-lived client which closed before the query; the live API
	// covers an idle connection that transfers no bytes between polls.
	if onlineUsers, apiMode, err := j.xrayService.GetOnlineUsers(); err != nil {
		logger.Debug("get online users from xray api failed:", err)
	} else if apiMode {
		liveUsersObserved = true
		activeEmails, liveOnly = mergeLiveOnlineEmails(activeEmails, deltaActive, onlineUsers)
		// Traffic persistence normally updates last_online only for a non-zero
		// delta. Keep the informational last-online field fresh for a client
		// whose connection is currently idle. Failure here does not affect the
		// in-memory online view or any accounting barrier.
		if err := j.inboundService.BumpClientsLastOnline(liveOnly); err != nil {
			logger.Warning("bump last online for connected clients failed:", err)
		}
	}

	// User-level online stats cannot attribute an idle connection to one inbound
	// tag. Tags are therefore derived only from byte deltas; if there is no
	// recent tag the frontend deliberately falls back to the accurate email-level
	// online signal instead of fabricating an inbound attribution.
	activeInboundTags := make([]string, 0, len(traffics))
	for _, tr := range traffics {
		if tr != nil && tr.IsInbound && tr.Up+tr.Down > 0 {
			activeInboundTags = append(activeInboundTags, tr.Tag)
		}
	}
	if liveUsersObserved {
		j.inboundService.RefreshLocalOnlineClientsWithLiveUsers(activeEmails, activeInboundTags, liveOnly)
	} else {
		j.inboundService.RefreshLocalOnlineClients(activeEmails, activeInboundTags)
	}
}

// onlineSnapshotPayload is intentionally separate from traffic persistence so
// a failed or quarantined accounting batch can still notify connected browser
// clients of the best available online state.
func (j *XrayTrafficJob) onlineSnapshotPayload() map[string]any {
	lastOnlineMap, err := j.inboundService.GetClientsLastOnline()
	if err != nil {
		logger.Warning("get clients last online failed:", err)
	}
	if lastOnlineMap == nil {
		lastOnlineMap = make(map[string]int64)
	}
	onlineClients := j.inboundService.GetOnlineClients()
	if onlineClients == nil {
		onlineClients = []string{}
	}
	return map[string]any{
		"onlineClients":            onlineClients,
		"onlineByGuid":             j.inboundService.GetOnlineClientsByGuid(),
		"unattributedOnlineByGuid": j.inboundService.GetUnattributedOnlineClientsByGuid(),
		"activeInbounds":           j.inboundService.GetActiveInboundsByGuid(),
		"lastOnlineMap":            lastOnlineMap,
	}
}

func (j *XrayTrafficJob) broadcastOnlineSnapshot() {
	if websocket.HasSubscribers(websocket.MessageTypeTraffic) {
		websocket.BroadcastTraffic(j.onlineSnapshotPayload())
	}
}

func (j *XrayTrafficJob) informTrafficToExternalAPI(inboundTraffics []*xray.Traffic, clientTraffics []*xray.ClientTraffic) {
	informURL, err := j.settingService.GetExternalTrafficInformURI()
	if err != nil {
		logger.Warning("get ExternalTrafficInformURI failed:", err)
		return
	}
	informURL, err = service.SanitizePublicHTTPURL(informURL, false)
	if err != nil {
		logger.Warning("ExternalTrafficInformURI blocked:", err)
		return
	}
	requestBody, err := json.Marshal(map[string]any{"clientTraffics": clientTraffics, "inboundTraffics": inboundTraffics})
	if err != nil {
		logger.Warning("parse client/inbound traffic failed:", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, informURL, bytes.NewReader(requestBody))
	if err != nil {
		logger.Warning("create ExternalTrafficInformURI request failed:", err)
		return
	}
	request.Header.Set("Content-Type", "application/json; charset=UTF-8")
	response, err := service.NewSafePublicHTTPClient(15 * time.Second).Do(request)
	if err != nil {
		logger.Warning("POST ExternalTrafficInformURI failed:", err)
		return
	}
	defer response.Body.Close()
	// The delivery endpoint's response is not part of the accounting contract.
	// Drain only a small bounded prefix so a hostile server cannot consume panel
	// memory or leave an unbounded connection in the transport pool.
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		logger.Warningf("POST ExternalTrafficInformURI returned HTTP %d", response.StatusCode)
	}
}
