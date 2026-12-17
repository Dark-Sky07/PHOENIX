package job

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/web/service"
	"github.com/Dark-Sky07/phoenix/internal/xray"

	"gorm.io/gorm"
)

// IPWithTimestamp tracks an IP address with its last seen timestamp
type IPWithTimestamp struct {
	IP        string `json:"ip"`
	Timestamp int64  `json:"timestamp"`
}

// CheckClientIpJob monitors client IP addresses and manages IP blocking based
// on configured limits. The per-client IPs come from the core's online-stats
// API when the running core supports it (no access log needed), falling back
// to access-log parsing on older cores.
type CheckClientIpJob struct {
	lastClear     int64
	disAllowedIps []string
	xrayService   service.XrayService

	fail2BanMu        sync.Mutex
	fail2BanCheckedAt time.Time
	fail2BanAvailable bool
}

var job *CheckClientIpJob

const (
	defaultXrayAPIPort  = 62789
	ipStaleAfterSeconds = int64(30 * 60)
	// Fail2Ban availability changes only when an administrator installs,
	// removes, or reconfigures it. Avoid spawning fail2ban-client every ten
	// seconds while still detecting such a change promptly.
	fail2BanProbeCacheTTL = time.Minute
)

type ipLimitInboundSnapshot struct {
	inbounds []ipLimitInbound
	hasLimit bool
}

type ipLimitInbound struct {
	inbound *model.Inbound
	clients []model.Client
}

type ipLimitClient struct {
	inbound     *model.Inbound
	clients     []model.Client
	limitIP     int
	clientFound bool
}

// NewCheckClientIpJob creates a new client IP monitoring job instance.
func NewCheckClientIpJob() *CheckClientIpJob {
	job = new(CheckClientIpJob)
	return job
}

func (j *CheckClientIpJob) Run() {
	if j.lastClear == 0 {
		j.lastClear = time.Now().Unix()
	}

	fail2BanEnabled := isFail2BanEnabled()
	var snapshot *ipLimitInboundSnapshot
	hasLimit := false
	if fail2BanEnabled {
		var err error
		snapshot, err = j.loadIPLimitInboundSnapshot()
		if err != nil {
			j.checkError(err)
		} else {
			hasLimit = snapshot.hasLimit
		}
	}

	f2bInstalled := false
	if hasLimit {
		f2bInstalled = j.cachedFail2BanInstalled()
	}

	if observed, apiMode := j.collectFromOnlineAPI(); apiMode {
		if fail2BanEnabled {
			j.processObservedWithSnapshot(observed, j.resolveEnforce(hasLimit, f2bInstalled), true, snapshot)
		}
		// The core tracks online IPs itself, so no access log is needed in this
		// mode; still rotate a user-configured access log hourly so it doesn't
		// grow unboundedly. The enforcement-triggered rotation is skipped —
		// nothing here reads the log.
		if j.checkAccessLogAvailable(false) && time.Now().Unix()-j.lastClear > 3600 {
			j.clearAccessLog()
		}
		return
	}

	shouldClearAccessLog := false
	isAccessLogAvailable := j.checkAccessLogAvailable(hasLimit)

	if fail2BanEnabled && isAccessLogAvailable {
		shouldClearAccessLog = j.processLogFile(j.resolveEnforce(hasLimit, f2bInstalled), snapshot)
	}

	if shouldClearAccessLog || (isAccessLogAvailable && time.Now().Unix()-j.lastClear > 3600) {
		j.clearAccessLog()
	}
}

// resolveEnforce decides whether limits can actually be enforced this run,
// warning when fail2ban is missing on a platform that needs it.
func (j *CheckClientIpJob) resolveEnforce(hasLimit, f2bInstalled bool) bool {
	if hasLimit && runtime.GOOS != "windows" && !f2bInstalled {
		logger.Warning("[LimitIP] Fail2Ban is not installed, Please install Fail2Ban from the x-ui bash menu.")
		return false
	}
	return hasLimit
}

// collectFromOnlineAPI builds per-email IP observations (email -> ip ->
// last-seen unix seconds) from the core's online-stats API. ok=false means the
// API is unavailable — xray not running, an older core, or a transient gRPC
// failure — and the caller must fall back to access-log parsing.
func (j *CheckClientIpJob) collectFromOnlineAPI() (map[string]map[string]int64, bool) {
	onlineUsers, ok, err := j.xrayService.GetOnlineUsers()
	if err != nil {
		logger.Debug("[LimitIP] online-stats API unavailable this run:", err)
		return nil, false
	}
	if !ok {
		return nil, false
	}
	now := time.Now().Unix()
	observed := make(map[string]map[string]int64, len(onlineUsers))
	for _, user := range onlineUsers {
		for _, entry := range user.IPs {
			// No localhost guard needed here: the core's OnlineMap.AddIP drops
			// 127.0.0.1/[::1] itself, so they never reach this list.
			ts := entry.LastSeen
			if ts <= 0 {
				ts = now
			}
			if _, exists := observed[user.Email]; !exists {
				observed[user.Email] = make(map[string]int64)
			}
			if existing, seen := observed[user.Email][entry.IP]; !seen || ts > existing {
				observed[user.Email][entry.IP] = ts
			}
		}
	}
	return observed, true
}

func (j *CheckClientIpJob) clearAccessLog() {
	accessLogPath, err := xray.GetAccessLogPath()
	if err != nil {
		j.checkError(err)
		return
	}
	if accessLogPath == "" || accessLogPath == "none" {
		return
	}

	file, err := os.Open(accessLogPath)
	if err != nil {
		j.checkError(err)
		return
	}
	defer file.Close()

	// These durable records contain client IP addresses. Keep new files private
	// to the panel account; existing files retain their administrator-chosen
	// permissions when opened for append.
	logAccessP, err := os.OpenFile(xray.GetAccessPersistentLogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		j.checkError(err)
		return
	}
	defer logAccessP.Close()

	if _, err = io.Copy(logAccessP, file); err != nil {
		j.checkError(err)
		return
	}
	if err = os.Truncate(accessLogPath, 0); err != nil {
		j.checkError(err)
		return
	}

	j.lastClear = time.Now().Unix()
}

// loadIPLimitInboundSnapshot reads only the fields the IP-limit loop needs.
// A single snapshot is shared by the limit check and the observed-client pass,
// preventing a full inbound scan plus one settings lookup per active client on
// every ten-second job tick.
func (j *CheckClientIpJob) loadIPLimitInboundSnapshot() (*ipLimitInboundSnapshot, error) {
	var inbounds []model.Inbound
	err := database.GetDB().Model(&model.Inbound{}).
		Select("id", "enable", "protocol", "settings", "tag").
		Order("id ASC").
		Find(&inbounds).Error
	if err != nil {
		return nil, err
	}

	snapshot := &ipLimitInboundSnapshot{
		inbounds: make([]ipLimitInbound, 0, len(inbounds)),
	}
	for i := range inbounds {
		inbound := &inbounds[i]
		clients := clientsFromInboundSettings(inbound.Settings)
		for _, client := range clients {
			if client.LimitIP > 0 {
				snapshot.hasLimit = true
				break
			}
		}
		snapshot.inbounds = append(snapshot.inbounds, ipLimitInbound{
			inbound: inbound,
			clients: clients,
		})
	}
	return snapshot, nil
}

// resolve returns the first inbound whose serialized settings match the email,
// preserving getInboundByEmail's first-inbound behavior while reusing the
// already parsed client list from this run's snapshot.
func (s *ipLimitInboundSnapshot) resolve(email string) (ipLimitClient, bool) {
	for _, entry := range s.inbounds {
		if !strings.Contains(entry.inbound.Settings, email) {
			continue
		}
		resolved := ipLimitClient{
			inbound: entry.inbound,
			clients: entry.clients,
		}
		for _, client := range entry.clients {
			if client.Email == email {
				resolved.limitIP = client.LimitIP
				resolved.clientFound = true
				break
			}
		}
		return resolved, true
	}
	return ipLimitClient{}, false
}

func clientsFromInboundSettings(settingsData string) []model.Client {
	if settingsData == "" {
		return nil
	}
	settings := map[string][]model.Client{}
	_ = json.Unmarshal([]byte(settingsData), &settings)
	return settings["clients"]
}

func (j *CheckClientIpJob) hasLimitIp() bool {
	snapshot, err := j.loadIPLimitInboundSnapshot()
	return err == nil && snapshot.hasLimit
}

func (j *CheckClientIpJob) processLogFile(enforce bool, snapshot *ipLimitInboundSnapshot) bool {

	ipRegex := regexp.MustCompile(`from (?:tcp:|udp:)?\[?([0-9a-fA-F\.:]+)\]?:\d+ accepted`)
	emailRegex := regexp.MustCompile(`email: (.+)$`)
	timestampRegex := regexp.MustCompile(`^(\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2})`)

	accessLogPath, err := xray.GetAccessLogPath()
	if err != nil {
		j.checkError(err)
		return false
	}
	if accessLogPath == "" || accessLogPath == "none" {
		return false
	}
	file, err := os.Open(accessLogPath)
	if err != nil {
		j.checkError(err)
		return false
	}
	defer file.Close()

	// Track IPs with their last seen timestamp
	inboundClientIps := make(map[string]map[string]int64, 100)

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()

		ipMatches := ipRegex.FindStringSubmatch(line)
		if len(ipMatches) < 2 {
			continue
		}

		ip := ipMatches[1]

		if ip == "127.0.0.1" || ip == "::1" {
			continue
		}

		emailMatches := emailRegex.FindStringSubmatch(line)
		if len(emailMatches) < 2 {
			continue
		}
		email := emailMatches[1]

		// Extract timestamp from log line
		var timestamp int64
		timestampMatches := timestampRegex.FindStringSubmatch(line)
		if len(timestampMatches) >= 2 {
			t, err := time.ParseInLocation("2006/01/02 15:04:05", timestampMatches[1], time.Local)
			if err == nil {
				timestamp = t.Unix()
			} else {
				timestamp = time.Now().Unix()
			}
		} else {
			timestamp = time.Now().Unix()
		}

		if _, exists := inboundClientIps[email]; !exists {
			inboundClientIps[email] = make(map[string]int64)
		}
		// Update timestamp - keep the latest
		if existingTime, ok := inboundClientIps[email][ip]; !ok || timestamp > existingTime {
			inboundClientIps[email][ip] = timestamp
		}
	}
	if err := scanner.Err(); err != nil {
		j.checkError(err)
	}

	return j.processObservedWithSnapshot(inboundClientIps, enforce, false, snapshot)
}

// processObserved runs collection + enforcement for one scan's observations
// (email -> ip -> last-seen unix seconds). observedAreLive marks the
// observations as live connections (online-stats API) rather than recent log
// lines: live entries bypass the stale cutoff, since a connection that opened
// hours ago is still live even though its timestamp is old.
func (j *CheckClientIpJob) processObserved(observed map[string]map[string]int64, enforce, observedAreLive bool) bool {
	snapshot, err := j.loadIPLimitInboundSnapshot()
	if err != nil {
		j.checkError(err)
	}
	return j.processObservedWithSnapshot(observed, enforce, observedAreLive, snapshot)
}

// processObservedWithSnapshot batches the tracking-row lookup for an observed
// set. Snapshot lookup avoids one LIKE query and one JSON parse per email;
// when the snapshot or batch read is unavailable, it falls back to the legacy
// per-client path so a transient database failure cannot change enforcement
// semantics for a healthy subsequent query.
func (j *CheckClientIpJob) processObservedWithSnapshot(observed map[string]map[string]int64, enforce, observedAreLive bool, snapshot *ipLimitInboundSnapshot) bool {
	if snapshot == nil || len(observed) == 0 {
		return j.processObservedIndividually(observed, enforce, observedAreLive)
	}

	emails := make([]string, 0, len(observed))
	for email := range observed {
		emails = append(emails, email)
	}
	sort.Strings(emails)

	records, err := j.getInboundClientIpsByEmails(emails)
	if err != nil {
		j.checkError(err)
		return j.processObservedIndividually(observed, enforce, observedAreLive)
	}

	shouldCleanLog := false
	orphanedEmails := make([]string, 0)
	for _, email := range emails {
		ipTimestamps := observed[email]
		resolved, exists := snapshot.resolve(email)
		if !exists {
			logger.Debugf("[LimitIP] skipping stale observed email %q (renamed or deleted)", email)
			orphanedEmails = append(orphanedEmails, email)
			continue
		}

		ipsWithTime := timestampsToIPWithTime(ipTimestamps)
		clientIpsRecord, exists := records[email]
		if !exists {
			// Preserve the legacy first-observation behavior: create its tracking
			// row now and defer any enforcement decision until the next scan.
			_ = j.addInboundClientIps(email, ipsWithTime)
			continue
		}

		shouldCleanLog = j.updateInboundClientIpsForClient(
			clientIpsRecord,
			resolved.inbound,
			resolved.clients,
			resolved.limitIP,
			resolved.clientFound,
			email,
			ipsWithTime,
			enforce,
			observedAreLive,
		) || shouldCleanLog
	}
	j.delInboundClientIpsForEmails(orphanedEmails)

	return shouldCleanLog
}

func (j *CheckClientIpJob) processObservedIndividually(observed map[string]map[string]int64, enforce, observedAreLive bool) bool {
	shouldCleanLog := false
	for email, ipTimestamps := range observed {
		inbound, err := j.getInboundByEmail(email)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				logger.Debugf("[LimitIP] skipping stale observed email %q (renamed or deleted)", email)
				j.delInboundClientIps(email)
			} else {
				j.checkError(err)
			}
			continue
		}

		ipsWithTime := timestampsToIPWithTime(ipTimestamps)
		clientIpsRecord, err := j.getInboundClientIps(email)
		if err != nil {
			_ = j.addInboundClientIps(email, ipsWithTime)
			continue
		}

		shouldCleanLog = j.updateInboundClientIps(clientIpsRecord, inbound, email, ipsWithTime, enforce, observedAreLive) || shouldCleanLog
	}
	return shouldCleanLog
}

func timestampsToIPWithTime(ipTimestamps map[string]int64) []IPWithTimestamp {
	ipsWithTime := make([]IPWithTimestamp, 0, len(ipTimestamps))
	for ip, timestamp := range ipTimestamps {
		ipsWithTime = append(ipsWithTime, IPWithTimestamp{IP: ip, Timestamp: timestamp})
	}
	return ipsWithTime
}

// mergeClientIps folds this scan's observations into the persisted set,
// dropping entries older than staleCutoff. newAlwaysLive exempts the new
// entries from that cutoff: an API-observed IP is a live connection by
// definition, even when its lastSeen (set at dispatch time) is hours old.
func mergeClientIps(old, new []IPWithTimestamp, staleCutoff int64, newAlwaysLive bool) map[string]int64 {
	ipMap := make(map[string]int64, len(old)+len(new))
	for _, ipTime := range old {
		if ipTime.Timestamp < staleCutoff {
			continue
		}
		ipMap[ipTime.IP] = ipTime.Timestamp
	}
	for _, ipTime := range new {
		if !newAlwaysLive && ipTime.Timestamp < staleCutoff {
			continue
		}
		if existingTime, ok := ipMap[ipTime.IP]; !ok || ipTime.Timestamp > existingTime {
			ipMap[ipTime.IP] = ipTime.Timestamp
		}
	}
	return ipMap
}

// selectIpsToBan splits the live IPs (sorted oldest-first by partitionLiveIps)
// into the newest `limit` entries to keep and the older remainder to ban.
func selectIpsToBan(live []IPWithTimestamp, limit int) (kept, banned []IPWithTimestamp) {
	if limit <= 0 || len(live) <= limit {
		return live, nil
	}
	cutoff := len(live) - limit
	return live[cutoff:], live[:cutoff]
}

func partitionLiveIps(ipMap map[string]int64, observedThisScan map[string]bool) (live, historical []IPWithTimestamp) {
	live = make([]IPWithTimestamp, 0, len(observedThisScan))
	historical = make([]IPWithTimestamp, 0, len(ipMap))
	now := time.Now().Unix()
	for ip, ts := range ipMap {
		entry := IPWithTimestamp{IP: ip, Timestamp: ts}
		// Consider an IP "live" if it was seen locally in this scan, OR if its
		// timestamp from the synced database is very recent (e.g. within 2 minutes).
		// This ensures cluster-wide limits work even if the IP was seen on another node.
		if observedThisScan[ip] || now-ts < 120 {
			live = append(live, entry)
		} else {
			historical = append(historical, entry)
		}
	}
	sort.Slice(live, func(i, j int) bool { return live[i].Timestamp < live[j].Timestamp })
	sort.Slice(historical, func(i, j int) bool { return historical[i].Timestamp < historical[j].Timestamp })
	return live, historical
}

// cachedFail2BanInstalled avoids spawning fail2ban-client on every job tick.
// The cache is per job instance, so normal test and one-shot callers retain a
// fresh probe when they create a new job.
func (j *CheckClientIpJob) cachedFail2BanInstalled() bool {
	if !isFail2BanEnabled() {
		return false
	}

	j.fail2BanMu.Lock()
	defer j.fail2BanMu.Unlock()
	if !j.fail2BanCheckedAt.IsZero() && time.Since(j.fail2BanCheckedAt) < fail2BanProbeCacheTTL {
		return j.fail2BanAvailable
	}
	j.fail2BanAvailable = j.checkFail2BanInstalled()
	j.fail2BanCheckedAt = time.Now()
	return j.fail2BanAvailable
}

func (j *CheckClientIpJob) checkFail2BanInstalled() bool {
	if !isFail2BanEnabled() {
		return false
	}

	cmd := "fail2ban-client"
	args := []string{"-h"}
	err := exec.Command(cmd, args...).Run()
	return err == nil
}

func isFail2BanEnabled() bool {
	value, ok := os.LookupEnv("XUI_ENABLE_FAIL2BAN")
	return !ok || value == "true"
}

func (j *CheckClientIpJob) checkAccessLogAvailable(iplimitActive bool) bool {
	accessLogPath, err := xray.GetAccessLogPath()
	if err != nil {
		return false
	}

	if accessLogPath == "none" || accessLogPath == "" {
		if iplimitActive {
			logger.Warning("[LimitIP] Access log path is not set, Please configure the access log path in Xray configs.")
		}
		return false
	}

	return true
}

func (j *CheckClientIpJob) checkError(e error) {
	if e != nil {
		logger.Warning("client ip job err:", e)
	}
}

func (j *CheckClientIpJob) getInboundClientIps(clientEmail string) (*model.InboundClientIps, error) {
	db := database.GetDB()
	inboundClientIps := &model.InboundClientIps{}
	err := db.Model(model.InboundClientIps{}).Where("client_email = ?", clientEmail).First(inboundClientIps).Error
	if err != nil {
		return nil, err
	}
	return inboundClientIps, nil
}

func (j *CheckClientIpJob) getInboundClientIpsByEmails(clientEmails []string) (map[string]*model.InboundClientIps, error) {
	records := make(map[string]*model.InboundClientIps, len(clientEmails))
	if len(clientEmails) == 0 {
		return records, nil
	}

	var rows []model.InboundClientIps
	if err := database.GetDB().Where("client_email IN ?", clientEmails).Find(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		records[rows[i].ClientEmail] = &rows[i]
	}
	return records, nil
}

func (j *CheckClientIpJob) addInboundClientIps(clientEmail string, ipsWithTime []IPWithTimestamp) error {
	inboundClientIps := &model.InboundClientIps{}
	jsonIps, err := json.Marshal(ipsWithTime)
	j.checkError(err)

	inboundClientIps.ClientEmail = clientEmail
	inboundClientIps.Ips = string(jsonIps)

	db := database.GetDB()
	tx := db.Begin()

	defer func() {
		if err == nil {
			tx.Commit()
		} else {
			tx.Rollback()
		}
	}()

	err = tx.Save(inboundClientIps).Error
	if err != nil {
		return err
	}
	return nil
}

// delInboundClientIps drops the inbound_client_ips tracking row for an email
// that no longer maps to any inbound (a renamed or deleted client), so stale
// access-log entries don't keep a ghost row alive (#4963).
func (j *CheckClientIpJob) delInboundClientIps(clientEmail string) {
	j.delInboundClientIpsForEmails([]string{clientEmail})
}

func (j *CheckClientIpJob) delInboundClientIpsForEmails(clientEmails []string) {
	if len(clientEmails) == 0 {
		return
	}
	if err := database.GetDB().Where("client_email IN ?", clientEmails).Delete(&model.InboundClientIps{}).Error; err != nil {
		j.checkError(err)
	}
}

func (j *CheckClientIpJob) updateInboundClientIps(inboundClientIps *model.InboundClientIps, inbound *model.Inbound, clientEmail string, newIpsWithTime []IPWithTimestamp, enforce, observedAreLive bool) bool {
	if inbound.Settings == "" {
		logger.Debug("wrong data:", inbound)
		return false
	}

	clients := clientsFromInboundSettings(inbound.Settings)
	var limitIP int
	var clientFound bool
	for _, client := range clients {
		if client.Email == clientEmail {
			limitIP = client.LimitIP
			clientFound = true
			break
		}
	}
	return j.updateInboundClientIpsForClient(inboundClientIps, inbound, clients, limitIP, clientFound, clientEmail, newIpsWithTime, enforce, observedAreLive)
}

func (j *CheckClientIpJob) updateInboundClientIpsForClient(inboundClientIps *model.InboundClientIps, inbound *model.Inbound, clients []model.Client, limitIP int, clientFound bool, clientEmail string, newIpsWithTime []IPWithTimestamp, enforce, observedAreLive bool) bool {
	if inbound.Settings == "" {
		logger.Debug("wrong data:", inbound)
		return false
	}

	if !enforce || !clientFound || limitIP <= 0 || !inbound.Enable {
		// Nothing to enforce (collection-only run, no limit, client missing, or
		// inbound disabled): record the observed IPs for the panel and return.
		jsonIps, _ := json.Marshal(newIpsWithTime)
		inboundClientIps.Ips = string(jsonIps)
		db := database.GetDB()
		db.Save(inboundClientIps)
		return false
	}

	// Parse old IPs from database
	var oldIpsWithTime []IPWithTimestamp
	if inboundClientIps.Ips != "" {
		json.Unmarshal([]byte(inboundClientIps.Ips), &oldIpsWithTime)
	}

	ipMap := mergeClientIps(oldIpsWithTime, newIpsWithTime, time.Now().Unix()-ipStaleAfterSeconds, observedAreLive)

	// only ips seen in this scan count toward the limit. see
	// partitionLiveIps.
	observedThisScan := make(map[string]bool, len(newIpsWithTime))
	for _, ipTime := range newIpsWithTime {
		observedThisScan[ipTime.IP] = true
	}
	liveIps, historicalIps := partitionLiveIps(ipMap, observedThisScan)

	shouldCleanLog := false
	j.disAllowedIps = []string{}

	// historical db-only ips are excluded from this count on purpose.
	keptLive, bannedLive := selectIpsToBan(liveIps, limitIP)
	if len(bannedLive) > 0 {
		shouldCleanLog = true

		logIpFile, err := os.OpenFile(xray.GetIPLimitLogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			logger.Errorf("failed to open IP limit log file: %s", err)
			return false
		}
		defer logIpFile.Close()
		ipLogger := log.New(logIpFile, "", log.LstdFlags)

		// log format is load-bearing: x-ui.sh create_iplimit_jails builds
		// filter.d/3x-ipl.conf with
		//   failregex = \[LIMIT_IP\]\s*Email\s*=\s*<F-USER>.+</F-USER>\s*\|\|\s*Disconnecting OLD IP\s*=\s*<ADDR>\s*\|\|\s*Timestamp\s*=\s*\d+
		// don't change the wording.
		for _, ipTime := range bannedLive {
			j.disAllowedIps = append(j.disAllowedIps, ipTime.IP)
			ipLogger.Printf("[LIMIT_IP] Email = %s || Disconnecting OLD IP = %s || Timestamp = %d", clientEmail, ipTime.IP, ipTime.Timestamp)
		}

		// Best-effort authentication refresh; Xray RemoveUser does not
		// guarantee that already established connections are closed.
		j.disconnectClientTemporarily(inbound, clientEmail, clients)
	}

	// keep kept-live + historical in the blob so the panel keeps showing
	// recently seen ips. banned live ips are already in the fail2ban log
	// and will reappear in the next scan if they reconnect.
	dbIps := make([]IPWithTimestamp, 0, len(keptLive)+len(historicalIps))
	dbIps = append(dbIps, keptLive...)
	dbIps = append(dbIps, historicalIps...)
	jsonIps, _ := json.Marshal(dbIps)
	inboundClientIps.Ips = string(jsonIps)

	db := database.GetDB()
	err := db.Save(inboundClientIps).Error
	if err != nil {
		logger.Error("failed to save inboundClientIps:", err)
		return false
	}

	if len(j.disAllowedIps) > 0 {
		logger.Infof("[LIMIT_IP] Client %s: Kept %d live IPs, queued %d old IPs for fail2ban", clientEmail, len(keptLive), len(j.disAllowedIps))
	}

	return shouldCleanLog
}

// disconnectClientTemporarily briefly removes and re-adds authentication.
// This is best effort and does not prove existing connections are terminated;
// it must not be used as evidence for traffic reconciliation or quota release.
func (j *CheckClientIpJob) disconnectClientTemporarily(inbound *model.Inbound, clientEmail string, clients []model.Client) {
	var xrayAPI xray.XrayAPI
	apiPort := j.resolveXrayAPIPort()

	err := xrayAPI.Init(apiPort)
	if err != nil {
		logger.Warningf("[LIMIT_IP] Failed to init Xray API for disconnection: %v", err)
		return
	}
	defer xrayAPI.Close()

	// Find the client config
	var clientConfig map[string]any
	for _, client := range clients {
		if client.Email == clientEmail {
			// Convert client to map for API
			clientBytes, _ := json.Marshal(client)
			json.Unmarshal(clientBytes, &clientConfig)
			break
		}
	}

	if clientConfig == nil {
		return
	}

	// Only perform remove/re-add for protocols supported by XrayAPI.AddUser
	protocol := string(inbound.Protocol)
	switch protocol {
	case "vmess", "vless", "trojan", "shadowsocks", "hysteria", "masque":
		// supported protocols, continue
	default:
		logger.Warningf("[LIMIT_IP] Temporary disconnect is not supported for protocol %s on inbound %s", protocol, inbound.Tag)
		return
	}

	// For Shadowsocks, ensure the required "cipher" field is present by
	// reading it from the inbound settings (e.g., settings["method"]).
	if string(inbound.Protocol) == "shadowsocks" {
		var inboundSettings map[string]any
		if err := json.Unmarshal([]byte(inbound.Settings), &inboundSettings); err != nil {
			logger.Warningf("[LIMIT_IP] Failed to parse inbound settings for shadowsocks cipher: %v", err)
		} else {
			if method, ok := inboundSettings["method"].(string); ok && method != "" {
				clientConfig["cipher"] = method
			}
		}
	}

	// Temporarily remove the user from authentication. Existing sessions may
	// continue; no accounting or quota decision can rely on this call alone.
	err = xrayAPI.RemoveUser(inbound.Tag, clientEmail)
	if err != nil {
		logger.Warningf("[LIMIT_IP] Failed to remove user %s: %v", clientEmail, err)
		return
	}

	// Give the authentication refresh a moment; this is not a drain barrier.
	time.Sleep(100 * time.Millisecond)

	// Re-add user to allow new connections
	err = xrayAPI.AddUser(protocol, inbound.Tag, clientConfig)
	if err != nil {
		logger.Warningf("[LIMIT_IP] Failed to re-add user %s: %v", clientEmail, err)
	}
}

// resolveXrayAPIPort returns the API inbound port from running config, then template config, then default.
func (j *CheckClientIpJob) resolveXrayAPIPort() int {
	var configErr error
	var templateErr error

	if port, err := getAPIPortFromConfigPath(xray.GetConfigPath()); err == nil {
		return port
	} else {
		configErr = err
	}

	db := database.GetDB()
	var template model.Setting
	if err := db.Where("key = ?", "xrayTemplateConfig").First(&template).Error; err == nil {
		if port, parseErr := getAPIPortFromConfigData([]byte(template.Value)); parseErr == nil {
			return port
		} else {
			templateErr = parseErr
		}
	} else {
		templateErr = err
	}

	logger.Warningf(
		"[LIMIT_IP] Could not determine Xray API port from config or template; falling back to default port %d (config error: %v, template error: %v)",
		defaultXrayAPIPort,
		configErr,
		templateErr,
	)

	return defaultXrayAPIPort
}

func getAPIPortFromConfigPath(configPath string) (int, error) {
	configData, err := os.ReadFile(configPath)
	if err != nil {
		return 0, err
	}

	return getAPIPortFromConfigData(configData)
}

func getAPIPortFromConfigData(configData []byte) (int, error) {
	xrayConfig := &xray.Config{}
	if err := json.Unmarshal(configData, xrayConfig); err != nil {
		return 0, err
	}

	for _, inboundConfig := range xrayConfig.InboundConfigs {
		if inboundConfig.Tag == "api" && inboundConfig.Port > 0 {
			return inboundConfig.Port, nil
		}
	}

	return 0, errors.New("api inbound port not found")
}

func (j *CheckClientIpJob) getInboundByEmail(clientEmail string) (*model.Inbound, error) {
	db := database.GetDB()
	inbound := &model.Inbound{}

	err := db.Model(&model.Inbound{}).Where("settings LIKE ?", "%"+clientEmail+"%").First(inbound).Error
	if err != nil {
		return nil, err
	}

	return inbound, nil
}
