package service

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/amneziawg"
	"github.com/Dark-Sky07/phoenix/internal/amneziawgnet"
	"github.com/Dark-Sky07/phoenix/internal/config"
	"github.com/Dark-Sky07/phoenix/internal/database"
	"github.com/Dark-Sky07/phoenix/internal/database/model"
	"github.com/Dark-Sky07/phoenix/internal/l2tp"
	"github.com/Dark-Sky07/phoenix/internal/logger"
	"github.com/Dark-Sky07/phoenix/internal/openvpn"
	"github.com/Dark-Sky07/phoenix/internal/pppvpn"
	"github.com/Dark-Sky07/phoenix/internal/util/common"
	"github.com/Dark-Sky07/phoenix/internal/util/sys"
	"github.com/Dark-Sky07/phoenix/internal/xray"

	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
)

// ProcessState represents the current state of a system process.
type ProcessState string

// Process state constants
const (
	Running ProcessState = "running" // Process is running normally
	Stop    ProcessState = "stop"    // Process is stopped
	Error   ProcessState = "error"   // Process is in error state
	Unknown ProcessState = "unknown" // Process has not yet been observed
)

// MaxDatabaseImportBytes bounds both multipart uploads and the subsequent
// temporary-file copy. A full panel database can be substantial, so the limit
// remains generous while preventing an authenticated request from filling disk.
const MaxDatabaseImportBytes int64 = 512 << 20

const (
	xrayToolTimeout   = 10 * time.Second
	xrayToolMaxOutput = 64 << 10
)

// runXrayTool executes a bundled key-generation helper with a short deadline
// and a strict output cap. These helpers run on interactive API requests, so a
// broken/corrupt binary must not leave a handler blocked or grow its buffers.
func runXrayTool(arguments ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), xrayToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, xray.GetBinaryPath(), arguments...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	output, readErr := io.ReadAll(io.LimitReader(stdout, xrayToolMaxOutput+1))
	if len(output) > xrayToolMaxOutput {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return "", fmt.Errorf("Xray helper timed out: %w", ctx.Err())
	}
	if readErr != nil {
		return "", readErr
	}
	if len(output) > xrayToolMaxOutput {
		return "", common.NewError("Xray helper output exceeds 64 KiB limit")
	}
	if waitErr != nil {
		return "", waitErr
	}
	return string(output), nil
}

func normalizeXrayToolLabel(label string) string {
	return strings.NewReplacer(
		" ", "",
		"-", "",
		"_", "",
		"(", "",
		")", "",
	).Replace(strings.ToLower(strings.TrimSpace(label)))
}

// canonicalXrayToolFieldName maps labels that Xray has renamed while keeping
// the API response stable. Current Xray releases (including v26.11.9) print
// the x25519 public key as "Password (PublicKey)"; it is not a user password.
func canonicalXrayToolFieldName(label string) string {
	if label == "passwordpublickey" {
		return "publickey"
	}
	return label
}

func parseXrayToolFields(output string, fields ...string) (map[string]string, error) {
	wanted := make(map[string]string, len(fields))
	for _, field := range fields {
		wanted[normalizeXrayToolLabel(field)] = field
	}
	values := make(map[string]string, len(fields))
	for _, line := range strings.Split(output, "\n") {
		label, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		key := canonicalXrayToolFieldName(normalizeXrayToolLabel(label))
		if _, needed := wanted[key]; needed {
			if value = strings.TrimSpace(value); value != "" {
				values[key] = value
			}
		}
	}
	for key, field := range wanted {
		if values[key] == "" {
			return nil, common.NewErrorf("Xray helper output is missing %s", field)
		}
	}
	return values, nil
}

// DaemonStatus represents a host-managed VPN daemon group. Unlike Xray,
// OpenVPN and L2TP are reconciled by their own jobs, so the dashboard needs
// the number of managed inbounds and online clients in addition to process
// state.
type DaemonStatus struct {
	State         ProcessState `json:"state"`
	ErrorMsg      string       `json:"errorMsg"`
	InboundCount  int          `json:"inboundCount"`
	OnlineClients int          `json:"onlineClients"`
	ManualStop    bool         `json:"manualStop"`
}

// Status represents comprehensive system and application status information.
// It includes CPU, memory, disk, network statistics, and managed process status.
type Status struct {
	CounterIncidents   CounterIncidentStatus    `json:"counterIncidents"`
	NodeSnapshotSafety NodeSnapshotSafetyStatus `json:"nodeSnapshotSafety"`
	T                  time.Time                `json:"-"`
	Cpu                float64                  `json:"cpu"`
	CpuCores           int                      `json:"cpuCores"`
	LogicalPro         int                      `json:"logicalPro"`
	CpuSpeedMhz        float64                  `json:"cpuSpeedMhz"`
	Mem                struct {
		Current uint64 `json:"current"`
		Total   uint64 `json:"total"`
	} `json:"mem"`
	Swap struct {
		Current uint64 `json:"current"`
		Total   uint64 `json:"total"`
	} `json:"swap"`
	Disk struct {
		Current uint64 `json:"current"`
		Total   uint64 `json:"total"`
	} `json:"disk"`
	DiskIO struct {
		Read  uint64 `json:"read"`
		Write uint64 `json:"write"`
	} `json:"diskIO"`
	DiskTraffic struct {
		Read  uint64 `json:"read"`
		Write uint64 `json:"write"`
	} `json:"diskTraffic"`
	Xray struct {
		State    ProcessState `json:"state"`
		ErrorMsg string       `json:"errorMsg"`
		Version  string       `json:"version"`
	} `json:"xray"`
	NativeSidecar NativeSidecarStatus `json:"nativeSidecar"`
	OpenVPN       DaemonStatus        `json:"openvpn"`
	L2TP          DaemonStatus        `json:"l2tp"`
	PPPVPN        DaemonStatus        `json:"pppvpn"`
	AmneziaWG     struct {
		Configured bool `json:"configured"`
		Running    bool `json:"running"`
	} `json:"amneziawg"`
	PanelVersion string    `json:"panelVersion"`
	PanelGuid    string    `json:"panelGuid"`
	Uptime       uint64    `json:"uptime"`
	Loads        []float64 `json:"loads"`
	TcpCount     int       `json:"tcpCount"`
	UdpCount     int       `json:"udpCount"`
	NetIO        struct {
		Up      uint64 `json:"up"`
		Down    uint64 `json:"down"`
		PktUp   uint64 `json:"pktUp"`
		PktDown uint64 `json:"pktDown"`
	} `json:"netIO"`
	NetTraffic struct {
		Sent    uint64 `json:"sent"`
		Recv    uint64 `json:"recv"`
		PktSent uint64 `json:"pktSent"`
		PktRecv uint64 `json:"pktRecv"`
	} `json:"netTraffic"`
	PublicIP struct {
		IPv4 string `json:"ipv4"`
		IPv6 string `json:"ipv6"`
	} `json:"publicIP"`
	AppStats struct {
		Threads uint32 `json:"threads"`
		Mem     uint64 `json:"mem"`
		Uptime  uint64 `json:"uptime"`
	} `json:"appStats"`
}

// Release represents information about a software release from GitHub.
type Release struct {
	TagName    string `json:"tag_name"` // The tag name of the release
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

type xrayReleaseAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Digest             string `json:"digest"`
}

type xrayRelease struct {
	TagName    string             `json:"tag_name"`
	Draft      bool               `json:"draft"`
	Prerelease bool               `json:"prerelease"`
	Assets     []xrayReleaseAsset `json:"assets"`
}

// ServerService provides business logic for server monitoring and management.
// It handles system status collection, IP detection, and application statistics.
type ServerService struct {
	xrayService        XrayService
	inboundService     InboundService
	settingService     SettingService
	cachedIPv4         string
	cachedIPv6         string
	noIPv6             bool
	mu                 sync.Mutex
	lastCPUTimes       cpu.TimesStat
	hasLastCPUSample   bool
	hasNativeCPUSample bool
	emaCPU             float64
	cachedCpuSpeedMhz  float64
	lastCpuInfoAttempt time.Time

	lastStatusMu sync.RWMutex
	lastStatus   *Status

	versionsCacheMu sync.Mutex
	versionsCache   *cachedXrayVersions
}

type cachedXrayVersions struct {
	versions  []string
	fetchedAt time.Time
}

const (
	// A full 100-release GitHub response now exceeds the bounded metadata
	// limit because every release carries a growing asset list. We only need a
	// small recent window: the newest compatible numeric-tagged Xray archive is
	// near the head, and a bounded response keeps the UI update check reliable.
	xrayReleasesAPIURL       = "https://api.github.com/repos/XTLS/Xray-core/releases?per_page=20"
	maxXrayReleaseResponse   = 8 << 20
	xrayVersionsCacheTTL     = 15 * time.Minute
	xrayVersionPatternString = `^v[0-9]+\.[0-9]+\.[0-9]+$`
)

var xrayVersionPattern = regexp.MustCompile(xrayVersionPatternString)

// allowedHistoryBuckets is the bucket-second whitelist for time-series
// aggregation endpoints (server + node metrics). Restricting it prevents
// callers from triggering arbitrary aggregation work and keeps the
// frontend's bucket selector self-documenting.
var allowedHistoryBuckets = map[int]bool{
	2:   true, // Real-time view
	30:  true, // 30s intervals
	60:  true, // 1m intervals
	120: true, // 2m intervals
	180: true, // 3m intervals
	300: true, // 5m intervals
}

// IsAllowedHistoryBucket reports whether a bucket-seconds value is in the
// whitelist used by /server/history, /server/cpuHistory, /server/xrayMetricsHistory,
// /server/xrayObservatoryHistory, and /nodes/history.
func IsAllowedHistoryBucket(bucketSeconds int) bool {
	return allowedHistoryBuckets[bucketSeconds]
}

// LastStatus returns the most recent Status snapshot collected by
// RefreshStatus. Safe for concurrent readers.
func (s *ServerService) LastStatus() *Status {
	s.lastStatusMu.RLock()
	defer s.lastStatusMu.RUnlock()
	return s.lastStatus
}

// RefreshStatus collects a new system snapshot, stores it as LastStatus, and
// appends it to the system-metrics time series. Returns the new snapshot (may
// be nil if collection failed). Called by the background ticker; the caller is
// responsible for any side effects (websocket broadcast, xray metrics sample).
func (s *ServerService) RefreshStatus() *Status {
	next := s.GetStatus(s.LastStatus())
	if next == nil {
		return nil
	}
	s.lastStatusMu.Lock()
	s.lastStatus = next
	s.lastStatusMu.Unlock()
	s.AppendStatusSample(time.Now(), next)
	return next
}

// GetXrayVersionsCached wraps GetXrayVersions with a TTL cache. On fetch
// failure we serve the last successful list (if any) so the UI doesn't go
// blank during a GitHub API hiccup; if there's no cache at all the underlying
// error is surfaced.
func (s *ServerService) GetXrayVersionsCached(forceRefresh bool) ([]string, error) {
	s.versionsCacheMu.Lock()
	cache := s.versionsCache
	s.versionsCacheMu.Unlock()
	if !forceRefresh && cache != nil && time.Since(cache.fetchedAt) <= xrayVersionsCacheTTL {
		return cache.versions, nil
	}
	versions, err := s.GetXrayVersions()
	if err != nil {
		if cache != nil {
			logger.Warning("GetXrayVersionsCached: serving stale list:", err)
			return cache.versions, nil
		}
		return nil, err
	}
	s.versionsCacheMu.Lock()
	s.versionsCache = &cachedXrayVersions{versions: versions, fetchedAt: time.Now()}
	s.versionsCacheMu.Unlock()
	return versions, nil
}

// GetDefaultLogOutboundTags scans the default Xray config for freedom and
// blackhole outbound tags so /getXrayLogs can colour-code log lines without
// the controller re-doing the JSON walk. Falls back to the historical
// "direct"/"blocked" defaults when the config can't be read.
func (s *ServerService) GetDefaultLogOutboundTags() (freedoms, blackholes []string) {
	config, err := s.settingService.GetDefaultXrayConfig()
	if err == nil && config != nil {
		if cfgMap, ok := config.(map[string]any); ok {
			if outbounds, ok := cfgMap["outbounds"].([]any); ok {
				for _, outbound := range outbounds {
					obMap, ok := outbound.(map[string]any)
					if !ok {
						continue
					}
					tag, _ := obMap["tag"].(string)
					if tag == "" {
						continue
					}
					switch obMap["protocol"] {
					case "freedom":
						freedoms = append(freedoms, tag)
					case "blackhole":
						blackholes = append(blackholes, tag)
					}
				}
			}
		}
	}
	if len(freedoms) == 0 {
		freedoms = []string{"direct"}
	}
	if len(blackholes) == 0 {
		blackholes = []string{"blocked"}
	}
	return freedoms, blackholes
}

// AggregateCpuHistory returns up to maxPoints averaged buckets of size bucketSeconds.
// Kept for back-compat with the original /panel/api/server/cpuHistory/:bucket route;
// the response key is "cpu" (not "v") so legacy consumers parse unchanged.
func (s *ServerService) AggregateCpuHistory(bucketSeconds int, maxPoints int) []map[string]any {
	out := systemMetrics.aggregate("cpu", bucketSeconds, maxPoints)
	for _, p := range out {
		p["cpu"] = p["v"]
		delete(p, "v")
	}
	return out
}

// AggregateSystemMetric returns up to maxPoints averaged buckets for any
// known system metric (see SystemMetricKeys). Output points have keys
// {"t": unixSec, "v": value}; the caller decides how to format the value.
func (s *ServerService) AggregateSystemMetric(metric string, bucketSeconds int, maxPoints int) []map[string]any {
	return systemMetrics.aggregate(metric, bucketSeconds, maxPoints)
}

type LogEntry struct {
	DateTime    time.Time
	FromAddress string
	ToAddress   string
	Inbound     string
	Outbound    string
	Email       string
	Event       int
}

const publicIPResponseMaxBytes = 256

// publicIPHTTPClient reaches the fixed public-address discovery endpoints
// directly. It deliberately has no ambient proxy configuration and shares the
// public-host DNS-rebinding, response-header, and redirect protections used by
// other panel egress clients.
var publicIPHTTPClient = NewSafePublicHTTPClient(3 * time.Second)

func getPublicIP(endpoint string) string {
	return getPublicIPWithClient(publicIPHTTPClient, endpoint)
}

// getPublicIPWithClient is split out for deterministic response validation
// tests. Production always calls it with publicIPHTTPClient above.
func getPublicIPWithClient(client *http.Client, endpoint string) string {
	if client == nil {
		return "N/A"
	}
	target, err := url.ParseRequestURI(endpoint)
	if err != nil || target == nil || target.Scheme != "https" || target.Hostname() == "" || target.User != nil {
		return "N/A"
	}
	req, err := http.NewRequest(http.MethodGet, target.String(), nil)
	if err != nil {
		return "N/A"
	}
	resp, err := client.Do(req)
	if err != nil {
		return "N/A"
	}
	defer resp.Body.Close()

	// Do not accept redirects, blocked responses, or non-success status codes.
	// A redirect from an otherwise trusted provider could otherwise bypass the
	// fixed-endpoint assumption used for this low-priority status lookup.
	if resp.StatusCode != http.StatusOK {
		return "N/A"
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, publicIPResponseMaxBytes+1))
	if err != nil || len(body) > publicIPResponseMaxBytes {
		return "N/A"
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(string(body)))
	if err != nil || !isPublicWebhookIP(addr) {
		return "N/A"
	}
	return addr.Unmap().String()
}

func daemonStatus(running bool, errMsg string, inboundCount, onlineClients int, manualStop bool) DaemonStatus {
	state := Stop
	if running {
		state = Running
	} else if strings.TrimSpace(errMsg) != "" && !manualStop {
		state = Error
	}
	return DaemonStatus{
		State:         state,
		ErrorMsg:      errMsg,
		InboundCount:  inboundCount,
		OnlineClients: onlineClients,
		ManualStop:    manualStop,
	}
}

func (s *ServerService) GetStatus(lastStatus *Status) *Status {
	now := time.Now()
	status := &Status{
		T:                  now,
		CounterIncidents:   readCounterIncidentStatus(database.GetDB()),
		NodeSnapshotSafety: readNodeSnapshotSafetyStatus(database.GetDB()),
	}

	// CPU stats
	util, err := s.sampleCPUUtilization()
	if err != nil {
		logger.Warning("get cpu percent failed:", err)
	} else {
		status.Cpu = util
	}

	status.CpuCores, err = cpu.Counts(false)
	if err != nil {
		logger.Warning("get cpu cores count failed:", err)
	}

	status.LogicalPro = runtime.NumCPU()

	// CPU speed cache: read/refresh under s.mu — GetStatus runs concurrently
	// from the status ticker and the Telegram bot report path. The helper
	// goroutine only updates the cache (never the Status struct), so a
	// timed-out query can no longer write to a Status that was already
	// returned to its caller.
	s.mu.Lock()
	status.CpuSpeedMhz = s.cachedCpuSpeedMhz
	needCpuInfo := s.cachedCpuSpeedMhz == 0 && time.Since(s.lastCpuInfoAttempt) > 5*time.Minute
	if needCpuInfo {
		s.lastCpuInfoAttempt = time.Now()
	}
	s.mu.Unlock()
	if needCpuInfo {
		done := make(chan struct{})
		go func() {
			defer close(done)
			cpuInfos, err := cpu.Info()
			if err != nil {
				logger.Warning("get cpu info failed:", err)
				return
			}
			if len(cpuInfos) > 0 {
				s.mu.Lock()
				s.cachedCpuSpeedMhz = cpuInfos[0].Mhz
				s.mu.Unlock()
			} else {
				logger.Warning("could not find cpu info")
			}
		}()
		select {
		case <-done:
			s.mu.Lock()
			if s.cachedCpuSpeedMhz != 0 {
				status.CpuSpeedMhz = s.cachedCpuSpeedMhz
			}
			s.mu.Unlock()
		case <-time.After(1500 * time.Millisecond):
			logger.Warning("cpu info query timed out; will retry later")
		}
	} else if s.cachedCpuSpeedMhz != 0 {
		status.CpuSpeedMhz = s.cachedCpuSpeedMhz
	}

	// Uptime
	upTime, err := host.Uptime()
	if err != nil {
		logger.Warning("get uptime failed:", err)
	} else {
		status.Uptime = upTime
	}

	// Memory stats
	memInfo, err := mem.VirtualMemory()
	if err != nil {
		logger.Warning("get virtual memory failed:", err)
	} else {
		status.Mem.Current = memInfo.Used
		status.Mem.Total = memInfo.Total
	}

	swapInfo, err := mem.SwapMemory()
	if err != nil {
		logger.Warning("get swap memory failed:", err)
	} else {
		status.Swap.Current = swapInfo.Used
		status.Swap.Total = swapInfo.Total
	}

	// Disk stats
	diskInfo, err := disk.Usage("/")
	if err != nil {
		logger.Warning("get disk usage failed:", err)
	} else {
		status.Disk.Current = diskInfo.Used
		status.Disk.Total = diskInfo.Total
	}

	diskIOStats, err := disk.IOCounters()
	if err != nil {
		logger.Warning("get disk io counters failed:", err)
	} else {
		var totalRead, totalWrite uint64
		for _, counter := range diskIOStats {
			totalRead += counter.ReadBytes
			totalWrite += counter.WriteBytes
		}
		status.DiskTraffic.Read = totalRead
		status.DiskTraffic.Write = totalWrite

		if lastStatus != nil {
			duration := now.Sub(lastStatus.T)
			seconds := float64(duration) / float64(time.Second)
			if seconds > 0 && status.DiskTraffic.Read >= lastStatus.DiskTraffic.Read {
				status.DiskIO.Read = uint64(float64(status.DiskTraffic.Read-lastStatus.DiskTraffic.Read) / seconds)
			}
			if seconds > 0 && status.DiskTraffic.Write >= lastStatus.DiskTraffic.Write {
				status.DiskIO.Write = uint64(float64(status.DiskTraffic.Write-lastStatus.DiskTraffic.Write) / seconds)
			}
		}
	}

	// Load averages
	avgState, err := load.Avg()
	if err != nil {
		logger.Warning("get load avg failed:", err)
	} else {
		status.Loads = []float64{avgState.Load1, avgState.Load5, avgState.Load15}
	}

	// Network stats
	ioStats, err := net.IOCounters(true)
	if err != nil {
		logger.Warning("get io counters failed:", err)
	} else {
		var totalSent, totalRecv, totalPktSent, totalPktRecv uint64
		for _, iface := range ioStats {
			name := strings.ToLower(iface.Name)
			if isVirtualInterface(name) {
				continue
			}
			totalSent += iface.BytesSent
			totalRecv += iface.BytesRecv
			totalPktSent += iface.PacketsSent
			totalPktRecv += iface.PacketsRecv
		}
		status.NetTraffic.Sent = totalSent
		status.NetTraffic.Recv = totalRecv
		status.NetTraffic.PktSent = totalPktSent
		status.NetTraffic.PktRecv = totalPktRecv

		if lastStatus != nil {
			duration := now.Sub(lastStatus.T)
			seconds := float64(duration) / float64(time.Second)
			up := uint64(float64(status.NetTraffic.Sent-lastStatus.NetTraffic.Sent) / seconds)
			down := uint64(float64(status.NetTraffic.Recv-lastStatus.NetTraffic.Recv) / seconds)
			status.NetIO.Up = up
			status.NetIO.Down = down
			if seconds > 0 && status.NetTraffic.PktSent >= lastStatus.NetTraffic.PktSent {
				status.NetIO.PktUp = uint64(float64(status.NetTraffic.PktSent-lastStatus.NetTraffic.PktSent) / seconds)
			}
			if seconds > 0 && status.NetTraffic.PktRecv >= lastStatus.NetTraffic.PktRecv {
				status.NetIO.PktDown = uint64(float64(status.NetTraffic.PktRecv-lastStatus.NetTraffic.PktRecv) / seconds)
			}
		}
	}

	// TCP/UDP connections
	status.TcpCount, err = sys.GetTCPCount()
	if err != nil {
		logger.Warning("get tcp connections failed:", err)
	}

	status.UdpCount, err = sys.GetUDPCount()
	if err != nil {
		logger.Warning("get udp connections failed:", err)
	}

	// IP fetching with caching
	showIp4ServiceLists := []string{
		"https://api4.ipify.org",
		"https://ipv4.icanhazip.com",
		"https://v4.api.ipinfo.io/ip",
		"https://ipv4.myexternalip.com/raw",
		"https://4.ident.me",
		"https://check-host.net/ip",
	}
	showIp6ServiceLists := []string{
		"https://api6.ipify.org",
		"https://ipv6.icanhazip.com",
		"https://v6.api.ipinfo.io/ip",
		"https://ipv6.myexternalip.com/raw",
		"https://6.ident.me",
	}

	// IP fetching with caching. The cached values are guarded by s.mu because
	// GetStatus is invoked from both the status ticker and the Telegram bot
	// report path; an unsynchronized swap of the string fields is a data race
	// (and a torn string read could crash the caller).
	s.mu.Lock()
	cachedIPv4 := s.cachedIPv4
	cachedIPv6 := s.cachedIPv6
	noIPv6 := s.noIPv6
	s.mu.Unlock()

	if cachedIPv4 == "" {
		for _, ip4Service := range showIp4ServiceLists {
			cachedIPv4 = getPublicIP(ip4Service)
			if cachedIPv4 != "N/A" {
				break
			}
		}
	}

	if cachedIPv6 == "" && !noIPv6 {
		for _, ip6Service := range showIp6ServiceLists {
			cachedIPv6 = getPublicIP(ip6Service)
			if cachedIPv6 != "N/A" {
				break
			}
		}
	}

	s.mu.Lock()
	s.cachedIPv4 = cachedIPv4
	s.cachedIPv6 = cachedIPv6
	if cachedIPv6 == "N/A" {
		s.noIPv6 = true
	}
	s.mu.Unlock()

	status.PublicIP.IPv4 = cachedIPv4
	status.PublicIP.IPv6 = cachedIPv6

	// Xray status
	if s.xrayService.IsXrayRunning() {
		status.Xray.State = Running
		status.Xray.ErrorMsg = ""
	} else {
		err := s.xrayService.GetXrayErr()
		if err != nil {
			status.Xray.State = Error
		} else {
			status.Xray.State = Stop
		}
		status.Xray.ErrorMsg = s.xrayService.GetXrayResult()
	}
	status.Xray.Version = s.xrayService.GetXrayVersion()
	status.NativeSidecar = NativeSidecarRuntimeStatus()

	var amneziawgCount int64
	if err := database.GetDB().Model(model.Inbound{}).
		Where("protocol = ? AND enable = ? AND node_id IS NULL", model.AmneziaWG, true).
		Count(&amneziawgCount).Error; err != nil {
		logger.Warning("count amneziawg inbounds failed:", err)
	}
	status.AmneziaWG.Configured = amneziawgCount > 0
	status.AmneziaWG.Running = amneziawgnet.GetManager().HasRunning()

	openvpnStatus := openvpn.GetManager().Status()
	status.OpenVPN = daemonStatus(
		openvpnStatus.Running,
		openvpnStatus.Error,
		openvpnStatus.InboundCount,
		openvpnStatus.OnlineClients,
		openvpnStatus.ManualStop,
	)
	l2tpStatus := l2tp.GetManager().Status()
	status.L2TP = daemonStatus(
		l2tpStatus.Running,
		l2tpStatus.Error,
		l2tpStatus.InboundCount,
		l2tpStatus.OnlineClients,
		l2tpStatus.ManualStop,
	)
	pppStatus := pppvpn.GetManager().Status()
	var pppInbounds int64
	if err := database.GetDB().Model(model.Inbound{}).
		Where("protocol IN ? AND enable = ? AND node_id IS NULL", []model.Protocol{model.SSTP, model.PPTP}, true).
		Count(&pppInbounds).Error; err != nil {
		logger.Warning("count SSTP/PPTP inbounds failed:", err)
	}
	// PPP session counters are durable checkpoints, not live presence; the
	// panel does not claim an online number it cannot verify from this table.
	status.PPPVPN = daemonStatus(
		pppStatus.Running,
		pppStatus.Error,
		int(pppInbounds),
		0,
		pppStatus.ManualStop,
	)
	status.PanelVersion = config.GetVersion()
	if guid, err := s.settingService.GetPanelGuid(); err == nil {
		status.PanelGuid = guid
	}

	// Application stats
	var rtm runtime.MemStats
	runtime.ReadMemStats(&rtm)
	status.AppStats.Mem = rtm.Sys
	status.AppStats.Threads = uint32(runtime.NumGoroutine())
	if p != nil && p.IsRunning() {
		status.AppStats.Uptime = p.GetUptime()
	} else {
		status.AppStats.Uptime = 0
	}

	return status
}

// AppendCpuSample is preserved for callers that only have the CPU number.
// New callers should prefer AppendStatusSample which writes the full set.
func (s *ServerService) AppendCpuSample(t time.Time, v float64) {
	systemMetrics.append("cpu", t, v)
}

// AppendStatusSample writes one tick of every metric we keep — CPU, memory
// percent, network throughput (bytes/s), online client count, and the three
// load averages. Called by RefreshStatus on the same @2s cadence as
// AppendCpuSample, so all series stay aligned.
func (s *ServerService) AppendStatusSample(t time.Time, status *Status) {
	if status == nil {
		return
	}
	systemMetrics.append("cpu", t, status.Cpu)
	if status.Mem.Total > 0 {
		systemMetrics.append("mem", t, float64(status.Mem.Current)*100.0/float64(status.Mem.Total))
	}
	if status.Swap.Total > 0 {
		systemMetrics.append("swap", t, float64(status.Swap.Current)*100.0/float64(status.Swap.Total))
	} else {
		systemMetrics.append("swap", t, 0)
	}
	systemMetrics.append("netUp", t, float64(status.NetIO.Up))
	systemMetrics.append("netDown", t, float64(status.NetIO.Down))
	systemMetrics.append("diskRead", t, float64(status.DiskIO.Read))
	systemMetrics.append("diskWrite", t, float64(status.DiskIO.Write))
	if status.Disk.Total > 0 {
		systemMetrics.append("diskUsage", t, float64(status.Disk.Current)*100.0/float64(status.Disk.Total))
	}
	systemMetrics.append("pktUp", t, float64(status.NetIO.PktUp))
	systemMetrics.append("pktDown", t, float64(status.NetIO.PktDown))
	systemMetrics.append("tcpCount", t, float64(status.TcpCount))
	systemMetrics.append("udpCount", t, float64(status.UdpCount))
	online := 0
	if p != nil && p.IsRunning() {
		online = len(p.GetOnlineClients())
	}
	systemMetrics.append("online", t, float64(online))
	if len(status.Loads) >= 3 {
		systemMetrics.append("load1", t, status.Loads[0])
		systemMetrics.append("load5", t, status.Loads[1])
		systemMetrics.append("load15", t, status.Loads[2])
	}
}

func (s *ServerService) sampleCPUUtilization() (float64, error) {
	// Try native platform-specific CPU implementation first (Windows, Linux, macOS)
	if pct, err := sys.CPUPercentRaw(); err == nil {
		s.mu.Lock()
		// First call to native method returns 0 (initializes baseline)
		if !s.hasNativeCPUSample {
			s.hasNativeCPUSample = true
			s.mu.Unlock()
			return 0, nil
		}
		// Smooth with EMA
		const alpha = 0.3
		if s.emaCPU == 0 {
			s.emaCPU = pct
		} else {
			s.emaCPU = alpha*pct + (1-alpha)*s.emaCPU
		}
		val := s.emaCPU
		s.mu.Unlock()
		return val, nil
	}
	// If native call fails, fall back to gopsutil times
	// Read aggregate CPU times (all CPUs combined)
	times, err := cpu.Times(false)
	if err != nil {
		return 0, err
	}
	if len(times) == 0 {
		return 0, fmt.Errorf("no cpu times available")
	}

	cur := times[0]

	s.mu.Lock()
	defer s.mu.Unlock()

	// If this is the first sample, initialize and return current EMA (0 by default)
	if !s.hasLastCPUSample {
		s.lastCPUTimes = cur
		s.hasLastCPUSample = true
		return s.emaCPU, nil
	}

	// Compute busy and total deltas
	// Note: Guest and GuestNice times are already included in User and Nice respectively,
	// so we exclude them to avoid double-counting (Linux kernel accounting)
	idleDelta := cur.Idle - s.lastCPUTimes.Idle
	busyDelta := (cur.User - s.lastCPUTimes.User) +
		(cur.System - s.lastCPUTimes.System) +
		(cur.Nice - s.lastCPUTimes.Nice) +
		(cur.Iowait - s.lastCPUTimes.Iowait) +
		(cur.Irq - s.lastCPUTimes.Irq) +
		(cur.Softirq - s.lastCPUTimes.Softirq) +
		(cur.Steal - s.lastCPUTimes.Steal)

	totalDelta := busyDelta + idleDelta

	// Update last sample for next time
	s.lastCPUTimes = cur

	// Guard against division by zero or negative deltas (e.g., counter resets)
	if totalDelta <= 0 {
		return s.emaCPU, nil
	}

	raw := 100.0 * (busyDelta / totalDelta)
	if raw < 0 {
		raw = 0
	}
	if raw > 100 {
		raw = 100
	}

	// Exponential moving average to smooth spikes
	const alpha = 0.3 // smoothing factor (0<alpha<=1). Higher = more responsive, lower = smoother
	if s.emaCPU == 0 {
		// Initialize EMA with the first real reading to avoid long warm-up from zero
		s.emaCPU = raw
	} else {
		s.emaCPU = alpha*raw + (1-alpha)*s.emaCPU
	}

	return s.emaCPU, nil
}

const (
	maxXrayArchiveBytes = 200 << 20
	maxXrayBinaryBytes  = 200 << 20
)

type xrayBinarySnapshot struct {
	exists   bool
	contents []byte
	mode     os.FileMode
}

func snapshotXrayBinary(path string) (xrayBinarySnapshot, error) {
	snapshot := xrayBinarySnapshot{mode: 0755}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return snapshot, nil
		}
		return snapshot, err
	}
	if info.IsDir() {
		return snapshot, fmt.Errorf("xray target is a directory: %s", path)
	}
	if info.Size() > maxXrayBinaryBytes {
		return snapshot, fmt.Errorf("existing xray binary exceeds %d bytes", maxXrayBinaryBytes)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return snapshot, err
	}
	snapshot.exists = true
	snapshot.contents = contents
	snapshot.mode = info.Mode().Perm()
	return snapshot, nil
}

func writeXrayBinaryAtomically(path string, source io.Reader, limit int64, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(path), ".xray-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	keep := false
	defer func() {
		_ = tmpFile.Close()
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()

	written, err := io.Copy(tmpFile, io.LimitReader(source, limit+1))
	if err != nil {
		return err
	}
	if written > limit {
		return fmt.Errorf("xray binary exceeds %d bytes", limit)
	}
	if err := tmpFile.Chmod(mode.Perm()); err != nil {
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		_ = os.Remove(path)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	keep = true
	return nil
}

func restoreXrayBinary(path string, snapshot xrayBinarySnapshot) error {
	if !snapshot.exists {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return writeXrayBinaryAtomically(path, bytes.NewReader(snapshot.contents), int64(maxXrayBinaryBytes), snapshot.mode)
}

func parseXrayVersion(tag string) ([3]int, bool) {
	var version [3]int
	if !xrayVersionPattern.MatchString(tag) {
		return version, false
	}
	parts := strings.Split(strings.TrimPrefix(tag, "v"), ".")
	for i := range version {
		value, err := strconv.Atoi(parts[i])
		if err != nil {
			return version, false
		}
		version[i] = value
	}
	return version, true
}

func compareXrayVersions(left, right string) int {
	leftVersion, leftOK := parseXrayVersion(left)
	rightVersion, rightOK := parseXrayVersion(right)
	if !leftOK || !rightOK {
		return 0
	}
	for i := range leftVersion {
		if leftVersion[i] > rightVersion[i] {
			return 1
		}
		if leftVersion[i] < rightVersion[i] {
			return -1
		}
	}
	return 0
}

func (s *ServerService) xrayArchiveName() string {
	osName := runtime.GOOS
	arch := runtime.GOARCH

	switch osName {
	case "darwin":
		osName = "macos"
	case "windows":
		osName = "windows"
	}

	switch arch {
	case "amd64":
		arch = "64"
	case "arm64":
		arch = "arm64-v8a"
	case "armv7":
		arch = "arm32-v7a"
	case "armv6":
		arch = "arm32-v6"
	case "armv5":
		arch = "arm32-v5"
	case "386":
		arch = "32"
	case "s390x":
		arch = "s390x"
	}

	return fmt.Sprintf("Xray-%s-%s.zip", osName, arch)
}

func findXrayAsset(release xrayRelease, name string) (xrayReleaseAsset, bool) {
	for _, asset := range release.Assets {
		if asset.Name == name {
			return asset, true
		}
	}
	return xrayReleaseAsset{}, false
}

func selectLatestXrayRelease(releases []xrayRelease, assetName string) (xrayRelease, bool) {
	var latest xrayRelease
	found := false
	for _, release := range releases {
		// Xray marks its published production builds as GitHub prereleases, so
		// the semantic tag format—not the prerelease flag—defines eligibility.
		if release.Draft || !xrayVersionPattern.MatchString(release.TagName) {
			continue
		}
		if _, ok := findXrayAsset(release, assetName); !ok {
			continue
		}
		if !found || compareXrayVersions(release.TagName, latest.TagName) > 0 {
			latest = release
			found = true
		}
	}
	return latest, found
}

func (s *ServerService) latestXrayRelease() (xrayRelease, error) {
	client := s.settingService.NewProxiedHTTPClient(30 * time.Second)
	req, err := http.NewRequest(http.MethodGet, xrayReleasesAPIURL, nil)
	if err != nil {
		return xrayRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "PHOENIX-Xray-Updater")
	resp, err := client.Do(req)
	if err != nil {
		return xrayRelease{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return xrayRelease{}, fmt.Errorf("get latest Xray-core release: unexpected HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxXrayReleaseResponse+1))
	if err != nil {
		return xrayRelease{}, err
	}
	if len(body) > maxXrayReleaseResponse {
		return xrayRelease{}, fmt.Errorf("Xray-core release metadata exceeds %d bytes", maxXrayReleaseResponse)
	}
	var releases []xrayRelease
	if err := json.Unmarshal(body, &releases); err != nil {
		return xrayRelease{}, fmt.Errorf("decode Xray-core release metadata: %w", err)
	}
	latest, ok := selectLatestXrayRelease(releases, s.xrayArchiveName())
	if !ok {
		return xrayRelease{}, fmt.Errorf("no compatible Xray-core release was found for %s", s.xrayArchiveName())
	}
	return latest, nil
}

func (s *ServerService) GetXrayVersions() ([]string, error) {
	latest, err := s.latestXrayRelease()
	if err != nil {
		return nil, err
	}
	return []string{latest.TagName}, nil
}

func (s *ServerService) StopXrayService() error {
	err := s.xrayService.StopXray()
	if err != nil {
		logger.Error("stop xray failed:", err)
		return err
	}
	return nil
}

func (s *ServerService) RestartXrayService() error {
	err := s.xrayService.RestartXray(true)
	if err != nil {
		logger.Error("start xray failed:", err)
		return err
	}
	return nil
}

func (s *ServerService) downloadXRay(release xrayRelease) (string, error) {
	fileName := s.xrayArchiveName()
	asset, ok := findXrayAsset(release, fileName)
	if !ok {
		return "", fmt.Errorf("Xray-core release %s does not contain %s", release.TagName, fileName)
	}
	archiveURL := asset.BrowserDownloadURL
	if archiveURL == "" {
		archiveURL = fmt.Sprintf("https://github.com/XTLS/Xray-core/releases/download/%s/%s", release.TagName, fileName)
	}

	client := s.settingService.NewProxiedHTTPClient(60 * time.Second)
	resp, err := client.Get(archiveURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download Xray-core %s: unexpected HTTP %d", release.TagName, resp.StatusCode)
	}
	if resp.ContentLength > maxXrayArchiveBytes {
		return "", fmt.Errorf("download Xray-core: archive exceeds %d bytes", maxXrayArchiveBytes)
	}

	file, err := os.CreateTemp("", "xray-*.zip")
	if err != nil {
		return "", err
	}
	path := file.Name()
	ok = false
	defer func() {
		_ = file.Close()
		if !ok {
			_ = os.Remove(path)
		}
	}()

	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, maxXrayArchiveBytes+1))
	if err != nil {
		return "", err
	}
	if written > maxXrayArchiveBytes {
		return "", fmt.Errorf("download Xray-core: archive exceeds %d bytes", maxXrayArchiveBytes)
	}
	if asset.Digest != "" {
		expectedDigest := strings.TrimSpace(asset.Digest)
		if !strings.HasPrefix(expectedDigest, "sha256:") {
			return "", fmt.Errorf("download Xray-core: unsupported asset digest %q", expectedDigest)
		}
		actualDigest := fmt.Sprintf("sha256:%x", hash.Sum(nil))
		if !strings.EqualFold(actualDigest, expectedDigest) {
			return "", fmt.Errorf("download Xray-core: SHA-256 digest mismatch")
		}
	}

	ok = true
	return path, nil
}

func (s *ServerService) UpdateXray(version string) error {
	if !xrayVersionPattern.MatchString(version) {
		return fmt.Errorf("invalid Xray-core version %q", version)
	}

	// Resolve the current highest release again at install time. The version
	// shown in the UI may be stale, and arbitrary tags must never become a
	// download primitive exposed by the panel API.
	latest, err := s.latestXrayRelease()
	if err != nil {
		return fmt.Errorf("resolve latest Xray-core release: %w", err)
	}
	if version != latest.TagName {
		return fmt.Errorf("Xray-core version %q is not the latest compatible release %s", version, latest.TagName)
	}

	// Download and validate the archive before stopping the active process, so
	// a network/API failure never disconnects users or leaves Xray stopped.
	zipFileName, err := s.downloadXRay(latest)
	if err != nil {
		return err
	}
	defer os.Remove(zipFileName)

	zipFile, err := os.Open(zipFileName)
	if err != nil {
		return err
	}
	defer zipFile.Close()

	stat, err := zipFile.Stat()
	if err != nil {
		return err
	}
	reader, err := zip.NewReader(zipFile, stat.Size())
	if err != nil {
		return err
	}
	requiredZipName := "xray"
	if runtime.GOOS == "windows" {
		requiredZipName = "xray.exe"
	}
	var coreEntry *zip.File
	for _, entry := range reader.File {
		if entry.Name == requiredZipName {
			coreEntry = entry
			break
		}
	}
	if coreEntry == nil {
		return fmt.Errorf("xray archive does not contain %q", requiredZipName)
	}
	if coreEntry.UncompressedSize64 > maxXrayBinaryBytes {
		return fmt.Errorf("xray binary exceeds %d bytes", maxXrayBinaryBytes)
	}

	// Validate the target and keep a bounded in-memory copy before stopping the
	// running process. If extraction or the first restart fails, restoring the
	// previous executable and starting it again is the difference between a
	// failed update and an avoidable outage.
	targetBinary := xray.GetBinaryPath()
	if runtime.GOOS == "windows" {
		targetBinary = filepath.Join(config.GetBinFolderPath(), "xray-windows-amd64.exe")
	}
	previous, err := snapshotXrayBinary(targetBinary)
	if err != nil {
		return fmt.Errorf("snapshot existing xray binary: %w", err)
	}
	installMode := os.FileMode(0755)
	if previous.exists {
		installMode = previous.mode
	}

	if err := s.StopXrayService(); err != nil {
		return fmt.Errorf("stop xray before latest update: %w", err)
	}

	// 3. Extract into a same-directory temporary file and rename it into
	// place. The rename is atomic on the supported local filesystems and the
	// existing executable's mode is preserved.
	copyZipFile := func(zipName string, fileName string) error {
		zipEntry, err := reader.Open(zipName)
		if err != nil {
			return err
		}
		defer zipEntry.Close()
		return writeXrayBinaryAtomically(fileName, zipEntry, int64(maxXrayBinaryBytes), installMode)
	}

	// Restore the previous executable and process whenever the replacement or
	// restart fails. The archive was fully validated before StopXrayService, so
	// this path is only for filesystem/process failures after the stop.
	restorePrevious := func() error {
		return restoreXrayBinary(targetBinary, previous)
	}
	rollback := func(cause error) error {
		if restoreErr := restorePrevious(); restoreErr != nil {
			logger.Error("restore previous Xray-core failed:", restoreErr)
			return fmt.Errorf("%w (rollback failed: %v)", cause, restoreErr)
		}
		if restartErr := s.xrayService.RestartXray(true); restartErr != nil {
			logger.Error("restart previous Xray-core after rollback failed:", restartErr)
			return fmt.Errorf("%w (rollback restart failed: %v)", cause, restartErr)
		}
		return fmt.Errorf("%w (update rolled back)", cause)
	}

	// 4. Extract correct binary
	err = copyZipFile(requiredZipName, targetBinary)
	if err != nil {
		return rollback(fmt.Errorf("install latest Xray-core: %w", err))
	}

	// 5. Restart xray. A process that rejects the generated configuration must
	// not leave users on a stopped service or a newly installed incompatible
	// core; put the old executable back and restart it instead.
	if err := s.xrayService.RestartXray(true); err != nil {
		logger.Error("start latest xray failed; rolling back:", err)
		return rollback(fmt.Errorf("start latest Xray-core: %w", err))
	}

	return nil
}

const maxLogRequestEntries = 10_000

func normalizeLogCount(raw string) (int, error) {
	count, err := strconv.Atoi(raw)
	if err != nil || count < 1 || count > maxLogRequestEntries {
		return 0, fmt.Errorf("count must be a number between 1 and %d", maxLogRequestEntries)
	}
	return count, nil
}

func (s *ServerService) GetLogs(count string, level string, syslog string) []string {
	countInt, err := normalizeLogCount(count)
	if err != nil {
		return []string{"Invalid count parameter - must be a number between 1 and 10000"}
	}
	var lines []string

	if syslog == "true" {
		// Check if running on Windows - journalctl is not available
		if runtime.GOOS == "windows" {
			return []string{"Syslog is not supported on Windows. Please use application logs instead by unchecking the 'Syslog' option."}
		}

		// Validate level parameter - only allow valid syslog levels
		validLevels := map[string]bool{
			"0": true, "emerg": true,
			"1": true, "alert": true,
			"2": true, "crit": true,
			"3": true, "err": true,
			"4": true, "warning": true,
			"5": true, "notice": true,
			"6": true, "info": true,
			"7": true, "debug": true,
		}
		if !validLevels[level] {
			return []string{"Invalid level parameter - must be a valid syslog level"}
		}

		// Use hardcoded command with validated parameters
		cmd := exec.Command("journalctl", "-u", "x-ui", "--no-pager", "-n", strconv.Itoa(countInt), "-p", level)
		var out bytes.Buffer
		cmd.Stdout = &out
		err = cmd.Run()
		if err != nil {
			return []string{"Failed to run journalctl command! Make sure systemd is available and x-ui service is registered."}
		}
		lines = strings.Split(out.String(), "\n")
	} else {
		lines = logger.GetLogs(countInt, level)
	}

	return lines
}

// PeerActivity is one peer's live embedded-Device-reported state, the
// counterpart of an Xray access-log entry: a tunnel logs no requests, only
// handshakes and bytes.
type PeerActivity struct {
	Interface  string `json:"interface" example:"awg1"`
	Tag        string `json:"tag" example:"inbound-51820"`
	InboundId  int    `json:"inboundId" example:"1"`
	Email      string `json:"email" example:"peer@example.com"`
	Endpoint   string `json:"endpoint" example:"203.0.113.9:51820"`
	AllowedIPs string `json:"allowedIPs" example:"10.8.1.2/32"`
	// Handshake is unix milliseconds, 0 when the peer has never connected.
	Handshake int64 `json:"handshake" example:"1735732800000"`
	Up        int64 `json:"up" example:"1048576"`
	Down      int64 `json:"down" example:"4194304"`
	Online    bool  `json:"online" example:"true"`
}

// amneziawgOnlineWindow mirrors the standard WireGuard convention (and this
// fork's own prior kernel-module behavior): a handshake this recent counts
// as online.
const amneziawgOnlineWindow = 180 * time.Second

// AmneziaWGLogs is what the overview's AmneziaWG log view renders: the live
// per-peer activity of every running embedded interface, plus the panel's
// own recent AmneziaWG lifecycle log lines that explain a peer being absent
// from Peers at all.
type AmneziaWGLogs struct {
	Peers   []PeerActivity `json:"peers"`
	Events  []string       `json:"events" example:"[\"2025/01/01 12:00:00 amneziawg: started interface awg1 for inbound 1\"]"`
	Running bool           `json:"running" example:"true"`
}

// amneziawgEventMarker selects the panel's own AmneziaWG log lines: every
// logger call in internal/amneziawg, internal/amneziawgnet and their jobs
// prefixes its message with it.
const amneziawgEventMarker = "amneziawg"

// amneziawgLogActivity gathers live PeerActivity rows across every enabled,
// non-node-hosted AmneziaWG inbound, newest handshake first. An inbound
// amneziawgnet has no running Device for yet (not reconciled, disabled,
// errored) contributes no rows -- not reported as an error, since the
// caller (GetAmneziaWGLogs) already has a device-agnostic Running flag from
// amneziawgnet.GetManager().HasRunning() for that.
// clampUint64ToInt64 saturates at math.MaxInt64 instead of wrapping negative,
// for a live uint64 byte counter (amneziawgnet's own UAPI-dump snapshot, not
// a DB-accumulated total) going into an int64 API field -- unreachable in
// practice at real traffic volumes, but a silent negative value would be
// worse than a saturated one if it were ever hit.
func clampUint64ToInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func amneziawgLogActivity() []PeerActivity {
	var inbounds []*model.Inbound
	if err := database.GetDB().
		Where("protocol = ? AND enable = ? AND node_id IS NULL", model.AmneziaWG, true).
		Find(&inbounds).Error; err != nil {
		logger.Warning("amneziawg logs: list inbounds failed:", err)
		return nil
	}

	now := time.Now()
	var out []PeerActivity
	for _, inbound := range inbounds {
		inst, ok := amneziawg.InstanceFromInbound(inbound)
		if !ok {
			continue
		}
		diag := amneziawgnet.Diagnose(inbound.Id, inst.Peers)
		if !diag.Running {
			continue
		}
		for _, cd := range diag.Clients {
			var handshakeMs int64
			online := false
			if !cd.LastHandshake.IsZero() {
				handshakeMs = cd.LastHandshake.UnixMilli()
				online = now.Sub(cd.LastHandshake) < amneziawgOnlineWindow
			}
			out = append(out, PeerActivity{
				Interface:  inst.InterfaceName,
				Tag:        inbound.Tag,
				InboundId:  inbound.Id,
				Email:      cd.Email,
				Endpoint:   cd.Endpoint,
				AllowedIPs: cd.AllowedIPs,
				Handshake:  handshakeMs,
				Up:         clampUint64ToInt64(cd.RxBytes),
				Down:       clampUint64ToInt64(cd.TxBytes),
				Online:     online,
			})
		}
	}
	slices.SortFunc(out, func(a, b PeerActivity) int {
		if a.Handshake != b.Handshake {
			return cmp.Compare(b.Handshake, a.Handshake)
		}
		return strings.Compare(a.Email, b.Email)
	})
	return out
}

// GetAmneziaWGLogs returns at most count peer rows and count event lines,
// optionally narrowed to rows whose text contains filter (case-insensitive),
// mirroring GetXrayLogs' own count+filter contract.
func (s *ServerService) GetAmneziaWGLogs(count string, filter string) *AmneziaWGLogs {
	limit, err := strconv.Atoi(count)
	if err != nil || limit < 1 || limit > 10000 {
		limit = 100
	}
	needle := strings.ToLower(strings.TrimSpace(filter))

	logs := &AmneziaWGLogs{Peers: []PeerActivity{}, Events: []string{}, Running: amneziawgnet.GetManager().HasRunning()}

	for _, peer := range amneziawgLogActivity() {
		if len(logs.Peers) >= limit {
			break
		}
		if needle != "" && !strings.Contains(strings.ToLower(peer.Email+" "+peer.Tag+" "+peer.Interface+" "+peer.Endpoint+" "+peer.AllowedIPs), needle) {
			continue
		}
		logs.Peers = append(logs.Peers, peer)
	}

	for _, line := range logger.GetLogs(10000, "debug") {
		if len(logs.Events) >= limit {
			break
		}
		if !strings.Contains(strings.ToLower(line), amneziawgEventMarker) {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(line), needle) {
			continue
		}
		logs.Events = append(logs.Events, line)
	}
	return logs
}

const (
	// The viewer only returns the newest requested records, so scanning an
	// unbounded Xray access log wastes memory and lets a noisy inbound turn a
	// log-view request into a panel-wide resource spike.
	xrayLogViewerMaxReadBytes = int64(64 << 20)
	xrayLogViewerMaxLineBytes = 1 << 20
)

// newXrayLogScanner seeks to the recent portion of an access log and discards
// a possible partial first line. maxBytes is an argument to keep this boundary
// directly testable without constructing a production-sized fixture.
func newXrayLogScanner(file *os.File, maxBytes int64) (*bufio.Scanner, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("xray log scan size must be positive")
	}
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxBytes {
		if _, err := file.Seek(info.Size()-maxBytes, io.SeekStart); err != nil {
			return nil, err
		}
	}

	reader := bufio.NewReaderSize(file, 64<<10)
	if info.Size() > maxBytes {
		// ReadSlice deliberately returns ErrBufferFull for a long partial line;
		// continue discarding fixed-size chunks instead of allocating that line.
		for {
			_, err := reader.ReadSlice('\n')
			if errors.Is(err, bufio.ErrBufferFull) {
				continue
			}
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			break
		}
	}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), xrayLogViewerMaxLineBytes)
	return scanner, nil
}

func (s *ServerService) GetXrayLogs(
	count string,
	filter string,
	showDirect string,
	showBlocked string,
	showProxy string,
	freedoms []string,
	blackholes []string) []LogEntry {

	const (
		Direct = iota
		Blocked
		Proxied
	)

	countInt, err := normalizeLogCount(count)
	if err != nil {
		// Keep this legacy no-error return API predictable and, most
		// importantly, never let a negative route parameter reach the slice
		// arithmetic below.
		countInt = 100
	}
	var entries []LogEntry

	pathToAccessLog, err := xray.GetAccessLogPath()
	if err != nil {
		return nil
	}

	file, err := os.Open(pathToAccessLog)
	if err != nil {
		return nil
	}
	defer file.Close()

	scanner, err := newXrayLogScanner(file, xrayLogViewerMaxReadBytes)
	if err != nil {
		return nil
	}

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		if line == "" || strings.Contains(line, "api -> api") {
			//skipping empty lines and api calls
			continue
		}

		if filter != "" && !strings.Contains(line, filter) {
			//applying filter if it's not empty
			continue
		}

		var entry LogEntry
		parts := strings.Fields(line)
		if len(parts) < 2 {
			// Malformed/truncated access-log line — nothing parseable.
			continue
		}

		for i, part := range parts {

			if i == 0 {
				dateTime, err := time.ParseInLocation("2006/01/02 15:04:05.999999", parts[0]+" "+parts[1], time.Local)
				if err != nil {
					continue
				}
				entry.DateTime = dateTime.UTC()
			}

			if part == "from" {
				if i+1 < len(parts) {
					entry.FromAddress = strings.TrimLeft(parts[i+1], "/")
				}
			} else if part == "accepted" {
				if i+1 < len(parts) {
					entry.ToAddress = strings.TrimLeft(parts[i+1], "/")
				}
			} else if strings.HasPrefix(part, "[") {
				entry.Inbound = part[1:]
			} else if strings.HasSuffix(part, "]") {
				entry.Outbound = part[:len(part)-1]
			} else if part == "email:" {
				if i+1 < len(parts) {
					entry.Email = parts[i+1]
				}
			}
		}

		if logEntryContains(line, freedoms) {
			if showDirect == "false" {
				continue
			}
			entry.Event = Direct
		} else if logEntryContains(line, blackholes) {
			if showBlocked == "false" {
				continue
			}
			entry.Event = Blocked
		} else {
			if showProxy == "false" {
				continue
			}
			entry.Event = Proxied
		}

		if len(entries) < countInt {
			entries = append(entries, entry)
		} else {
			// Retain only the requested newest records while scanning. The
			// underlying file can legitimately contain millions of entries.
			copy(entries, entries[1:])
			entries[len(entries)-1] = entry
		}
	}

	if err := scanner.Err(); err != nil {
		return nil
	}

	return entries
}

// isVirtualInterface returns true for loopback and virtual/tunnel interfaces
// that should be excluded from network traffic statistics.
func isVirtualInterface(name string) bool {
	// Exact matches
	if name == "lo" || name == "lo0" {
		return true
	}
	// Prefix matches for virtual/tunnel interfaces
	virtualPrefixes := []string{
		"loopback",
		"docker",
		"br-",
		"veth",
		"virbr",
		"tun",
		"tap",
		"wg",
		"tailscale",
		"zt",
	}
	for _, prefix := range virtualPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func logEntryContains(line string, suffixes []string) bool {
	for _, sfx := range suffixes {
		if strings.Contains(line, sfx+"]") {
			return true
		}
	}
	return false
}

func (s *ServerService) GetConfigJson() (any, error) {
	config, err := s.xrayService.GetXrayConfig()
	if err != nil {
		return nil, err
	}
	contents, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, err
	}

	var jsonData any
	err = json.Unmarshal(contents, &jsonData)
	if err != nil {
		return nil, err
	}

	return jsonData, nil
}

func (s *ServerService) GetDb() ([]byte, error) {
	if database.IsPostgres() {
		return s.exportPostgresDB()
	}
	// Update by manually trigger a checkpoint operation
	err := database.Checkpoint()
	if err != nil {
		return nil, err
	}
	// Open the file for reading
	file, err := os.Open(config.GetDBPath())
	if err != nil {
		return nil, err
	}
	defer file.Close()

	// Read the file contents
	fileContents, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}

	return fileContents, nil
}

// GetMigration produces a cross-engine migration file plus its filename: on a
// SQLite panel it returns a portable .dump (SQL text), and on a PostgreSQL panel
// it returns a .db SQLite database built from the live data. Either output can
// then seed a panel running on the other backend.
func (s *ServerService) GetMigration() ([]byte, string, error) {
	if database.IsPostgres() {
		tmp, err := os.CreateTemp("", "x-ui-migration-*.db")
		if err != nil {
			return nil, "", err
		}
		tmpPath := tmp.Name()
		tmp.Close()
		defer os.Remove(tmpPath)

		if err := database.ExportPostgresToSQLite(config.GetDBDSN(), tmpPath); err != nil {
			return nil, "", err
		}
		data, err := os.ReadFile(tmpPath)
		if err != nil {
			return nil, "", err
		}
		return data, "x-ui.db", nil
	}

	// SQLite panel: checkpoint so the .db reflects the latest writes, then dump.
	if err := database.Checkpoint(); err != nil {
		return nil, "", err
	}
	data, err := database.DumpSQLiteToBytes(config.GetDBPath())
	if err != nil {
		return nil, "", err
	}
	return data, "x-ui.dump", nil
}

func copyDatabaseImport(dst io.Writer, src io.Reader, limit int64) error {
	written, err := io.Copy(dst, io.LimitReader(src, limit+1))
	if err != nil {
		return err
	}
	if written > limit {
		return fmt.Errorf("database import exceeds %d MiB limit", limit>>20)
	}
	return nil
}

func (s *ServerService) ImportDB(file multipart.File) error {
	if database.IsPostgres() {
		return s.importPostgresDB(file)
	}
	// Check if the file is a SQLite database
	isValidDb, err := database.IsSQLiteDB(file)
	if err != nil {
		return common.NewErrorf("Error checking db file format: %v", err)
	}
	if !isValidDb {
		return common.NewError("Invalid db file format")
	}

	// Reset the file reader to the beginning
	_, err = file.Seek(0, 0)
	if err != nil {
		return common.NewErrorf("Error resetting file reader: %v", err)
	}

	// Save the file as a temporary file
	tempPath := fmt.Sprintf("%s.temp", config.GetDBPath())

	// Remove the existing temporary file (if any)
	if _, err := os.Stat(tempPath); err == nil {
		if errRemove := os.Remove(tempPath); errRemove != nil {
			return common.NewErrorf("Error removing existing temporary db file: %v", errRemove)
		}
	}

	// Create the temporary file
	tempFile, err := os.Create(tempPath)
	if err != nil {
		return common.NewErrorf("Error creating temporary db file: %v", err)
	}

	// Robust deferred cleanup for the temporary file
	defer func() {
		if tempFile != nil {
			if cerr := tempFile.Close(); cerr != nil {
				logger.Warningf("Warning: failed to close temp file: %v", cerr)
			}
		}
		if _, err := os.Stat(tempPath); err == nil {
			if rerr := os.Remove(tempPath); rerr != nil {
				logger.Warningf("Warning: failed to remove temp file: %v", rerr)
			}
		}
	}()

	// Save uploaded file to a temporary file with a second, service-layer size
	// limit. This remains effective for non-HTTP callers as well.
	if err = copyDatabaseImport(tempFile, file, MaxDatabaseImportBytes); err != nil {
		return common.NewErrorf("Error saving db: %v", err)
	}

	// Close temp file before opening via sqlite
	if err = tempFile.Close(); err != nil {
		return common.NewErrorf("Error closing temporary db file: %v", err)
	}
	tempFile = nil

	// Validate integrity (no migrations / side effects)
	if err = database.ValidateSQLiteDB(tempPath); err != nil {
		return common.NewErrorf("Invalid or corrupt db file: %v", err)
	}

	xrayStopped := true
	defer func() {
		if xrayStopped {
			if errR := s.RestartXrayService(); errR != nil {
				logger.Warningf("Failed to restart Xray after DB import error: %v", errR)
			}
		}
	}()
	if errStop := s.StopXrayService(); errStop != nil {
		logger.Warningf("Failed to stop Xray before DB import: %v", errStop)
	}

	if errClose := database.CloseDB(); errClose != nil {
		logger.Warningf("Failed to close existing DB before replacement: %v", errClose)
	}

	// Backup the current database for fallback
	fallbackPath := fmt.Sprintf("%s.backup", config.GetDBPath())

	// Remove the existing fallback file (if any)
	if _, err := os.Stat(fallbackPath); err == nil {
		if errRemove := os.Remove(fallbackPath); errRemove != nil {
			return common.NewErrorf("Error removing existing fallback db file: %v", errRemove)
		}
	}

	// Move the current database to the fallback location
	if err = os.Rename(config.GetDBPath(), fallbackPath); err != nil {
		return common.NewErrorf("Error backing up current db file: %v", err)
	}

	// Defer fallback cleanup ONLY if everything goes well
	defer func() {
		if _, err := os.Stat(fallbackPath); err == nil {
			if rerr := os.Remove(fallbackPath); rerr != nil {
				logger.Warningf("Warning: failed to remove fallback file: %v", rerr)
			}
		}
	}()

	// Move temp to DB path
	if err = os.Rename(tempPath, config.GetDBPath()); err != nil {
		// Restore from fallback
		if errRename := os.Rename(fallbackPath, config.GetDBPath()); errRename != nil {
			return common.NewErrorf("Error moving db file and restoring fallback: %v", errRename)
		}
		return common.NewErrorf("Error moving db file: %v", err)
	}

	// Open & migrate new DB
	if err = database.InitDB(config.GetDBPath()); err != nil {
		if errRename := os.Rename(fallbackPath, config.GetDBPath()); errRename != nil {
			return common.NewErrorf("Error migrating db and restoring fallback: %v", errRename)
		}
		return common.NewErrorf("Error migrating db: %v", err)
	}

	if err = s.inboundService.MigrateDB(); err != nil {
		return common.NewErrorf("Error migrating db: %v", err)
	}

	xrayStopped = false
	if err = s.RestartXrayService(); err != nil {
		return common.NewErrorf("Imported DB but failed to start Xray: %v", err)
	}

	return nil
}

// pgConnEnv turns the configured PostgreSQL DSN into the PG* environment used by
// pg_dump/pg_restore, keeping the password out of the process argument list.
func pgConnEnv(dsn string) (env []string, dbname string, err error) {
	u, err := url.Parse(strings.TrimSpace(dsn))
	if err != nil {
		return nil, "", err
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return nil, "", common.NewErrorf("unsupported DSN scheme %q", u.Scheme)
	}
	dbname = strings.TrimPrefix(u.Path, "/")
	if dbname == "" {
		return nil, "", common.NewError("PostgreSQL DSN is missing a database name")
	}
	host := u.Hostname()
	if host == "" {
		host = "127.0.0.1"
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	env = append(os.Environ(), "PGHOST="+host, "PGPORT="+port, "PGDATABASE="+dbname)
	if user := u.User.Username(); user != "" {
		env = append(env, "PGUSER="+user)
	}
	if pass, ok := u.User.Password(); ok {
		env = append(env, "PGPASSWORD="+pass)
	}
	if sslmode := u.Query().Get("sslmode"); sslmode != "" {
		env = append(env, "PGSSLMODE="+sslmode)
	}
	return env, dbname, nil
}

func (s *ServerService) exportPostgresDB() ([]byte, error) {
	bin, err := exec.LookPath("pg_dump")
	if err != nil {
		return nil, common.NewError("pg_dump not found on the server; install the postgresql-client package to back up a PostgreSQL database")
	}
	env, dbname, err := pgConnEnv(config.GetDBDSN())
	if err != nil {
		return nil, common.NewErrorf("invalid PostgreSQL DSN: %v", err)
	}
	cmd := exec.Command(bin, "--format=custom", "--no-owner", "--no-privileges", "--dbname", dbname)
	cmd.Env = env
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, common.NewErrorf("pg_dump failed: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}

func (s *ServerService) importPostgresDB(file multipart.File) error {
	header := make([]byte, 5)
	if _, err := file.ReadAt(header, 0); err != nil {
		return common.NewErrorf("Error reading dump file: %v", err)
	}
	if string(header) != "PGDMP" {
		return common.NewError("Invalid file: expected a PostgreSQL custom-format dump (.dump) created by this panel's Back Up")
	}
	if _, err := file.Seek(0, 0); err != nil {
		return common.NewErrorf("Error resetting file reader: %v", err)
	}

	bin, err := exec.LookPath("pg_restore")
	if err != nil {
		return common.NewError("pg_restore not found on the server; install the postgresql-client package to restore a PostgreSQL database")
	}
	env, dbname, err := pgConnEnv(config.GetDBDSN())
	if err != nil {
		return common.NewErrorf("invalid PostgreSQL DSN: %v", err)
	}

	tempFile, err := os.CreateTemp("", "x-ui-pg-restore-*.dump")
	if err != nil {
		return common.NewErrorf("Error creating temporary dump file: %v", err)
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)
	if err := copyDatabaseImport(tempFile, file, MaxDatabaseImportBytes); err != nil {
		tempFile.Close()
		return common.NewErrorf("Error saving dump: %v", err)
	}
	if err := tempFile.Close(); err != nil {
		return common.NewErrorf("Error closing temporary dump file: %v", err)
	}

	xrayStopped := true
	defer func() {
		if xrayStopped {
			if errR := s.RestartXrayService(); errR != nil {
				logger.Warningf("Failed to restart Xray after DB restore error: %v", errR)
			}
		}
	}()
	if errStop := s.StopXrayService(); errStop != nil {
		logger.Warningf("Failed to stop Xray before DB restore: %v", errStop)
	}

	if errClose := database.CloseDB(); errClose != nil {
		logger.Warningf("Failed to close existing DB before restore: %v", errClose)
	}

	cmd := exec.Command(bin,
		"--clean", "--if-exists", "--no-owner", "--no-privileges",
		"--single-transaction", "--dbname", dbname, tempPath,
	)
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	if errInit := database.InitDB(config.GetDBPath()); errInit != nil {
		return common.NewErrorf("Restore finished but reopening the database failed: %v", errInit)
	}
	if err := s.inboundService.MigrateDB(); err != nil {
		return common.NewErrorf("Error migrating restored db: %v", err)
	}

	if runErr != nil {
		return common.NewErrorf("pg_restore failed (database left unchanged): %v: %s", runErr, strings.TrimSpace(stderr.String()))
	}

	xrayStopped = false
	if err := s.RestartXrayService(); err != nil {
		return common.NewErrorf("Restored DB but failed to start Xray: %v", err)
	}
	return nil
}

// IsValidGeofileName validates that the filename is safe for geofile operations.
// It checks for path traversal attempts and ensures the filename contains only safe characters.
func (s *ServerService) IsValidGeofileName(filename string) bool {
	if filename == "" {
		return false
	}

	// Check for path traversal attempts
	if strings.Contains(filename, "..") {
		return false
	}

	// Check for path separators (both forward and backward slash)
	if strings.ContainsAny(filename, `/\`) {
		return false
	}

	// Check for absolute path indicators
	if filepath.IsAbs(filename) {
		return false
	}

	// Additional security: only allow alphanumeric, dots, underscores, and hyphens
	// This is stricter than the general filename regex
	validGeofilePattern := `^[a-zA-Z0-9._-]+\.dat$`
	matched, _ := regexp.MatchString(validGeofilePattern, filename)
	return matched
}

// maxGeofileBytes is intentionally generous for current country and domain
// databases while ensuring an update cannot exhaust the panel host's disk.
const maxGeofileBytes int64 = 64 << 20

type geofileEntry struct {
	URL      string
	FileName string
	SHA256   string
}

// pinnedGeofileAllowlist is intentionally versioned with the panel. Rule data
// is consumed by the privileged Xray process, so every release asset and
// digest is pinned rather than fetched from a mutable `latest` URL. A
// deliberate update is a reviewable source change that refreshes these values
// in both runtime and release packaging.
var pinnedGeofileAllowlist = map[string]geofileEntry{
	"geoip.dat":      {"https://github.com/Loyalsoldier/v2ray-rules-dat/releases/download/202612072204/geoip.dat", "geoip.dat", "00e3003d790c8e28cc5a177d296226dc0f630c296382abd00e6222064ecdc5a0"},
	"geosite.dat":    {"https://github.com/Loyalsoldier/v2ray-rules-dat/releases/download/202612072204/geosite.dat", "geosite.dat", "a663d9d784d01d49cf4fdd1bde073fa84f4fb831696fe098c04eda88ef886784"},
	"geoip_IR.dat":   {"https://github.com/chocolate4u/Iran-v2ray-rules/releases/download/202612181046/geoip.dat", "geoip_IR.dat", "d955b8ecd3461ad904938b11b4e80b66e88a28ad9469845555cecb105536637d"},
	"geosite_IR.dat": {"https://github.com/chocolate4u/Iran-v2ray-rules/releases/download/202612181046/geosite.dat", "geosite_IR.dat", "9376772f0ddc4cbbc9dc389d1c651702ce196aba7b4c3078f45d140511f267b5"},
	"geoip_RU.dat":   {"https://github.com/runetfreedom/russia-v2ray-rules-dat/releases/download/202612080432/geoip.dat", "geoip_RU.dat", "c85eff994bec05525cbced5268fa35c5fc56d10e5a6afb72b5304742c4fa080e"},
	"geosite_RU.dat": {"https://github.com/runetfreedom/russia-v2ray-rules-dat/releases/download/202612080432/geosite.dat", "geosite_RU.dat", "f3990c612876f94f79b58a0d08d73643a150909950f923046285fc68429f9ffc"},
}

func (s *ServerService) UpdateGeofile(fileName string) error {
	if fileName != "" {
		if _, ok := pinnedGeofileAllowlist[fileName]; !ok {
			return common.NewErrorf("Invalid geofile name: %q not in allowlist", fileName)
		}
	}

	client := s.settingService.NewProxiedHTTPClient(2 * time.Minute)
	downloadFile := func(entry geofileEntry, destPath string) error {
		req, err := http.NewRequest(http.MethodGet, entry.URL, nil)
		if err != nil {
			return common.NewErrorf("create geofile request: %v", err)
		}
		resp, err := client.Do(req)
		if err != nil {
			return common.NewErrorf("download geofile: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return common.NewErrorf("download geofile returned HTTP %d", resp.StatusCode)
		}
		if resp.ContentLength > maxGeofileBytes {
			return common.NewErrorf("geofile exceeds %d byte limit", maxGeofileBytes)
		}

		temporary, err := os.CreateTemp(filepath.Dir(destPath), "."+entry.FileName+"-*")
		if err != nil {
			return common.NewErrorf("create temporary geofile: %v", err)
		}
		temporaryPath := temporary.Name()
		defer os.Remove(temporaryPath)
		if err := temporary.Chmod(0o600); err != nil {
			_ = temporary.Close()
			return common.NewErrorf("secure temporary geofile: %v", err)
		}
		hash := sha256.New()
		written, copyErr := io.Copy(io.MultiWriter(temporary, hash), io.LimitReader(resp.Body, maxGeofileBytes+1))
		closeErr := temporary.Close()
		if copyErr != nil {
			return common.NewErrorf("save geofile: %v", copyErr)
		}
		if closeErr != nil {
			return common.NewErrorf("finalize geofile: %v", closeErr)
		}
		if written > maxGeofileBytes {
			return common.NewErrorf("geofile exceeds %d byte limit", maxGeofileBytes)
		}
		if actual := fmt.Sprintf("%x", hash.Sum(nil)); actual != entry.SHA256 {
			return common.NewError("geofile SHA-256 verification failed")
		}
		if err := os.Rename(temporaryPath, destPath); err != nil {
			return common.NewErrorf("install verified geofile: %v", err)
		}
		return nil
	}

	var errorMessages []string
	if fileName == "" {
		for _, entry := range pinnedGeofileAllowlist {
			destPath := filepath.Join(config.GetBinFolderPath(), entry.FileName)
			if err := downloadFile(entry, destPath); err != nil {
				errorMessages = append(errorMessages, fmt.Sprintf("Error downloading Geofile '%s': %v", entry.FileName, err))
			}
		}
	} else {
		entry := pinnedGeofileAllowlist[fileName]
		destPath := filepath.Join(config.GetBinFolderPath(), entry.FileName)
		if err := downloadFile(entry, destPath); err != nil {
			errorMessages = append(errorMessages, fmt.Sprintf("Error downloading Geofile '%s': %v", entry.FileName, err))
		}
	}

	if len(errorMessages) > 0 {
		return common.NewErrorf("%s", strings.Join(errorMessages, "\r\n"))
	}
	if err := s.RestartXrayService(); err != nil {
		return common.NewErrorf("updated geofile '%s' but failed to start Xray: %v", fileName, err)
	}
	return nil
}

func (s *ServerService) GetNewX25519Cert() (any, error) {
	output, err := runXrayTool("x25519")
	if err != nil {
		return nil, err
	}
	values, err := parseXrayToolFields(output, "Private key", "Public key")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"privateKey": values[normalizeXrayToolLabel("Private key")],
		"publicKey":  values[normalizeXrayToolLabel("Public key")],
	}, nil
}

func (s *ServerService) GetNewmldsa65() (any, error) {
	output, err := runXrayTool("mldsa65")
	if err != nil {
		return nil, err
	}
	values, err := parseXrayToolFields(output, "Seed", "Verify")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"seed":   values[normalizeXrayToolLabel("Seed")],
		"verify": values[normalizeXrayToolLabel("Verify")],
	}, nil
}

func (s *ServerService) GetNewEchCert(sni string) (any, error) {
	output, err := runXrayTool("tls", "ech", "--serverName", sni)
	if err != nil {
		return nil, err
	}
	lines := make([]string, 0, 4)
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) < 4 || lines[1] == "" || lines[3] == "" {
		return nil, common.NewError("invalid ech cert output")
	}
	return map[string]any{
		"echServerKeys": lines[3],
		"echConfigList": lines[1],
	}, nil
}

func (s *ServerService) GetNewVlessEnc() (any, error) {
	output, err := runXrayTool("vlessenc")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"auths": parseVlessEncAuths(output),
	}, nil
}

func parseVlessEncAuths(output string) []map[string]string {
	lines := strings.Split(output, "\n")
	var auths []map[string]string
	var current map[string]string

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Authentication:") {
			if current != nil {
				auths = append(auths, current)
			}
			label := strings.TrimSpace(strings.TrimPrefix(line, "Authentication:"))
			current = map[string]string{
				"id":    vlessEncAuthID(label),
				"label": label,
			}
		} else if strings.HasPrefix(line, `"decryption"`) || strings.HasPrefix(line, `"encryption"`) {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 && current != nil {
				key := strings.Trim(parts[0], `" `)
				val := strings.TrimSpace(parts[1])
				val = strings.TrimSuffix(val, ",")
				val = strings.Trim(val, `" `)
				current[key] = val
			}
		}
	}

	if current != nil {
		auths = append(auths, current)
	}

	return auths
}

func vlessEncAuthID(label string) string {
	normalized := strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(label))
	switch {
	case strings.Contains(normalized, "mlkem768"):
		return "mlkem768"
	case strings.Contains(normalized, "x25519"):
		return "x25519"
	default:
		return normalized
	}
}

func (s *ServerService) GetNewUUID() (map[string]string, error) {
	newUUID, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("failed to generate UUID: %w", err)
	}

	return map[string]string{
		"uuid": newUUID.String(),
	}, nil
}

func (s *ServerService) GetNewmlkem768() (any, error) {
	output, err := runXrayTool("mlkem768")
	if err != nil {
		return nil, err
	}
	values, err := parseXrayToolFields(output, "Seed", "Client")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"seed":   values[normalizeXrayToolLabel("Seed")],
		"client": values[normalizeXrayToolLabel("Client")],
	}, nil
}
