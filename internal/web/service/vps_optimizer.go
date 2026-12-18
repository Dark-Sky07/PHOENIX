package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/config"
	"github.com/Dark-Sky07/phoenix/internal/database"
)

const (
	vpsOptimizerManagedSwapName   = "phoenix-optimizer.swap"
	vpsOptimizerFstabMarker       = "# managed by PHOENIX VPS Optimizer"
	vpsOptimizerSysctlMarker      = "# managed by PHOENIX VPS Optimizer"
	vpsOptimizerMaxCommandOutput  = 2 << 20
	vpsOptimizerMaxResponseOutput = 32 << 10
)

// VPSOptimizerActionRequest intentionally contains no command, package, URL,
// repository, path, script, or argument fields. Every mutation is selected
// from a fixed allowlist below and maps to fixed command arguments.
type VPSOptimizerActionRequest struct {
	Action      string `json:"action"`
	Swappiness  *int   `json:"swappiness,omitempty"`
	SwapSizeGiB *int   `json:"swapSizeGiB,omitempty"`
}

// VPSOptimizerCapacity is a byte-count pair suitable for showing current use
// beside capacity without inferring a deterministic reclaim policy.
type VPSOptimizerCapacity struct {
	Current uint64 `json:"current"`
	Total   uint64 `json:"total"`
}

// VPSOptimizerMemoryPressure exposes MemAvailable and Linux PSI separately
// from the familiar used/total meter. Page cache can make a generic "used"
// metric look alarming even when the kernel can reclaim it, so an optimizer
// must use MemAvailable to describe whether allocation headroom is actually
// tight. The level is advisory; it never triggers an automatic process action.
type VPSOptimizerMemoryPressure struct {
	Available        uint64  `json:"available"`
	AvailablePercent float64 `json:"availablePercent"`
	Level            string  `json:"level"`
	PSIAvailable     bool    `json:"psiAvailable"`
	SomeAvg10        float64 `json:"someAvg10"`
	FullAvg10        float64 `json:"fullAvg10"`
}

// VPSOptimizerDatabasePool is a read-only view of the panel's own SQL pool.
// It deliberately exposes no controls: explicit XUI_DB_MAX_* environment
// values remain the operator-owned way to tune a deployment.
type VPSOptimizerDatabasePool struct {
	Available          bool   `json:"available"`
	Backend            string `json:"backend"`
	OpenConnections    int    `json:"openConnections"`
	InUseConnections   int    `json:"inUseConnections"`
	IdleConnections    int    `json:"idleConnections"`
	MaxOpenConnections int    `json:"maxOpenConnections"`
}

type VPSOptimizerSwappiness struct {
	Available            bool `json:"available"`
	Current              int  `json:"current"`
	Persisted            bool `json:"persisted"`
	PersistedValue       int  `json:"persistedValue"`
	LiveMatchesPersisted bool `json:"liveMatchesPersisted"`
	MinAllowed           int  `json:"minAllowed"`
	MaxAllowed           int  `json:"maxAllowed"`
}

type VPSOptimizerManagedSwap struct {
	Path                    string `json:"path"`
	Exists                  bool   `json:"exists"`
	Active                  bool   `json:"active"`
	Persisted               bool   `json:"persisted"`
	SizeBytes               uint64 `json:"sizeBytes"`
	LegacyRecoveryCopy      bool   `json:"legacyRecoveryCopy"`
	LegacyRecoverySizeBytes uint64 `json:"legacyRecoverySizeBytes"`
}

// VPSOptimizerCapabilities lets the UI accurately disable an operation that
// cannot run on this host instead of guessing from the browser.
type VPSOptimizerCapabilities struct {
	PackageUpdates      bool `json:"packageUpdates"`
	OperationalTools    bool `json:"operationalTools"`
	PackageCacheCleanup bool `json:"packageCacheCleanup"`
	FilesystemTrim      bool `json:"filesystemTrim"`
	ManagedSwap         bool `json:"managedSwap"`
	Swappiness          bool `json:"swappiness"`
	PanelMemoryRelease  bool `json:"panelMemoryRelease"`
}

// VPSOptimizerStatus is a Linux-only, read-only health snapshot. It describes
// what the kernel and fixed package-manager integrations can actually do; it
// never promises a hard RAM threshold or a RAM/swap usage ratio.
type VPSOptimizerStatus struct {
	Supported      bool                       `json:"supported"`
	Privileged     bool                       `json:"privileged"`
	Platform       string                     `json:"platform"`
	Distribution   string                     `json:"distribution"`
	Version        string                     `json:"version"`
	PackageManager string                     `json:"packageManager"`
	Memory         VPSOptimizerCapacity       `json:"memory"`
	Swap           VPSOptimizerCapacity       `json:"swap"`
	Swappiness     VPSOptimizerSwappiness     `json:"swappiness"`
	ManagedSwap    VPSOptimizerManagedSwap    `json:"managedSwap"`
	MemoryPressure VPSOptimizerMemoryPressure `json:"memoryPressure"`
	DatabasePool   VPSOptimizerDatabasePool   `json:"databasePool"`
	Recovery       VPSOptimizerRecoveryStatus `json:"recovery"`
	Capabilities   VPSOptimizerCapabilities   `json:"capabilities"`
	Warnings       []string                   `json:"warnings,omitempty"`
}

// VPSOptimizerActionResult includes only bounded, fixed-command output so the
// operator can confirm what happened without turning the panel into a shell.
type VPSOptimizerActionResult struct {
	Action  string `json:"action"`
	Message string `json:"message"`
	Output  string `json:"output,omitempty"`
}

type vpsCommandRunner func(context.Context, string, ...string) ([]byte, error)

type vpsCommandSpec struct {
	name  string
	args  []string
	label string
}

type vpsPackageManagerDefinition struct {
	name       string
	executable string
	update     []string
	upgrade    []string
	install    []string
	cacheClean []string
}

type detectedVPSPackageManager struct {
	definition vpsPackageManagerDefinition
	executable string
}

var vpsPackageManagers = []vpsPackageManagerDefinition{
	{
		name: "apt", executable: "apt-get",
		update:     []string{"update"},
		upgrade:    []string{"-y", "upgrade"},
		install:    []string{"-y", "install", "--no-install-recommends", "curl", "ca-certificates", "jq", "htop", "tmux", "lsof"},
		cacheClean: []string{"clean"},
	},
	{
		name: "dnf", executable: "dnf",
		upgrade:    []string{"-y", "upgrade"},
		install:    []string{"-y", "install", "curl", "ca-certificates", "jq", "htop", "tmux", "lsof"},
		cacheClean: []string{"clean", "all"},
	},
	{
		name: "yum", executable: "yum",
		upgrade:    []string{"-y", "update"},
		install:    []string{"-y", "install", "curl", "ca-certificates", "jq", "htop", "tmux", "lsof"},
		cacheClean: []string{"clean", "all"},
	},
	{
		name: "zypper", executable: "zypper",
		upgrade:    []string{"--non-interactive", "update"},
		install:    []string{"--non-interactive", "install", "curl", "ca-certificates", "jq", "htop", "tmux", "lsof"},
		cacheClean: []string{"clean", "--all"},
	},
	{
		name: "pacman", executable: "pacman",
		upgrade:    []string{"--noconfirm", "-Syu"},
		install:    []string{"--noconfirm", "-S", "curl", "ca-certificates", "jq", "htop", "tmux", "lsof"},
		cacheClean: []string{"--noconfirm", "-Scc"},
	},
	{
		name: "apk", executable: "apk",
		update:     []string{"update"},
		upgrade:    []string{"upgrade"},
		install:    []string{"add", "curl", "ca-certificates", "jq", "htop", "tmux", "lsof"},
		cacheClean: []string{"cache", "clean"},
	},
}

// VPSOptimizerService owns the small, strictly allowlisted host-maintenance
// surface. Its dependencies are fields to keep command selection and host
// detection unit-testable without executing anything during tests.
type VPSOptimizerService struct {
	actionMu sync.Mutex

	runCommand      vpsCommandRunner
	lookupPath      func(string) (string, error)
	readFile        func(string) ([]byte, error)
	lstat           func(string) (fs.FileInfo, error)
	mkdirAll        func(string, fs.FileMode) error
	chmod           func(string, fs.FileMode) error
	remove          func(string) error
	removeAll       func(string) error
	rename          func(string, string) error
	goos            func() string
	euid            func() int
	dataDir         func() string
	releaseGoMemory func() (before, after uint64)

	fstabPath        string
	sysctlConfigPath string
}

// NewVPSOptimizerService returns the production implementation. It never uses
// a shell, and all command names are resolved before execution.
func NewVPSOptimizerService() *VPSOptimizerService {
	return &VPSOptimizerService{
		runCommand:       runVPSOptimizerCommand,
		lookupPath:       exec.LookPath,
		readFile:         os.ReadFile,
		lstat:            os.Lstat,
		mkdirAll:         os.MkdirAll,
		chmod:            os.Chmod,
		remove:           os.Remove,
		removeAll:        os.RemoveAll,
		rename:           os.Rename,
		goos:             func() string { return runtime.GOOS },
		euid:             os.Geteuid,
		dataDir:          config.GetDBFolderPath,
		releaseGoMemory:  releaseUnusedGoMemory,
		fstabPath:        "/etc/fstab",
		sysctlConfigPath: "/etc/sysctl.d/99-phoenix-vps-optimizer.conf",
	}
}

func runVPSOptimizerCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	output := &vpsLimitedOutput{limit: vpsOptimizerMaxCommandOutput}
	cmd.Stdout = output
	cmd.Stderr = output
	err := cmd.Run()
	if output.truncated {
		output.buf.WriteString("\n[output truncated]")
	}
	return output.buf.Bytes(), err
}

type vpsLimitedOutput struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (w *vpsLimitedOutput) Write(p []byte) (int, error) {
	if remaining := w.limit - w.buf.Len(); remaining > 0 {
		if len(p) > remaining {
			_, _ = w.buf.Write(p[:remaining])
			w.truncated = true
		} else {
			_, _ = w.buf.Write(p)
		}
	} else if len(p) > 0 {
		w.truncated = true
	}
	// Report the complete write so a verbose package manager cannot fail solely
	// because the UI deliberately limits retained output.
	return len(p), nil
}

func (s *VPSOptimizerService) managedSwapPath() string {
	return filepath.Join(s.dataDir(), vpsOptimizerManagedSwapName)
}

func (s *VPSOptimizerService) readOSRelease() (name, version string) {
	data, err := s.readFile("/etc/os-release")
	if err != nil {
		return "Linux", ""
	}
	values := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		values[key] = strings.Trim(strings.TrimSpace(value), `"`)
	}
	name = values["PRETTY_NAME"]
	if name == "" {
		name = values["NAME"]
	}
	if name == "" {
		name = "Linux"
	}
	return name, values["VERSION_ID"]
}

func (s *VPSOptimizerService) detectPackageManager() (detectedVPSPackageManager, bool) {
	for _, definition := range vpsPackageManagers {
		path, err := s.lookupPath(definition.executable)
		if err == nil && path != "" {
			return detectedVPSPackageManager{definition: definition, executable: path}, true
		}
	}
	return detectedVPSPackageManager{}, false
}

const (
	vpsOptimizerCriticalMemoryAvailable = 64 << 20
	vpsOptimizerElevatedMemoryAvailable = 256 << 20
)

func parseProcMeminfo(data []byte) (memory, swap VPSOptimizerCapacity, err error) {
	fields := make(map[string]uint64)
	for _, line := range strings.Split(string(data), "\n") {
		name, rest, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		parts := strings.Fields(rest)
		if len(parts) == 0 {
			continue
		}
		value, parseErr := strconv.ParseUint(parts[0], 10, 64)
		if parseErr != nil {
			continue
		}
		fields[name] = value * 1024 // procfs reports KiB
	}
	memory.Total = fields["MemTotal"]
	available, hasAvailable := fields["MemAvailable"]
	if memory.Total == 0 || !hasAvailable {
		return memory, swap, errors.New("/proc/meminfo does not contain usable memory totals")
	}
	if available < memory.Total {
		memory.Current = memory.Total - available
	}
	swap.Total = fields["SwapTotal"]
	free := fields["SwapFree"]
	if free < swap.Total {
		swap.Current = swap.Total - free
	}
	return memory, swap, nil
}

// parseMemoryPSI reads Linux pressure stall information. Unlike a sampled RSS
// total, PSI reports time in which runnable work was delayed for memory. It is
// optional because older kernels and some containers do not expose it.
func parseMemoryPSI(data []byte) (someAvg10, fullAvg10 float64, err error) {
	found := false
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || (fields[0] != "some" && fields[0] != "full") {
			continue
		}
		for _, field := range fields[1:] {
			key, value, ok := strings.Cut(field, "=")
			if !ok || key != "avg10" {
				continue
			}
			parsed, parseErr := strconv.ParseFloat(value, 64)
			if parseErr != nil || parsed < 0 {
				return 0, 0, errors.New("memory PSI has an invalid avg10 value")
			}
			if fields[0] == "some" {
				someAvg10 = parsed
			} else {
				fullAvg10 = parsed
			}
			found = true
			break
		}
	}
	if !found {
		return 0, 0, errors.New("memory PSI does not contain an avg10 value")
	}
	return someAvg10, fullAvg10, nil
}

func assessMemoryPressure(memory VPSOptimizerCapacity, psiAvailable bool, someAvg10, fullAvg10 float64) VPSOptimizerMemoryPressure {
	pressure := VPSOptimizerMemoryPressure{Level: "unknown", PSIAvailable: psiAvailable, SomeAvg10: someAvg10, FullAvg10: fullAvg10}
	if memory.Total == 0 || memory.Current > memory.Total {
		return pressure
	}
	pressure.Available = memory.Total - memory.Current
	pressure.AvailablePercent = float64(pressure.Available) * 100 / float64(memory.Total)
	pressure.Level = "normal"
	// Keep the absolute floor as well as the percentage: 10% of a large host
	// is ample while 10% of a 1 GiB VPS is still only about 100 MiB. A sustained
	// PSI full stall means all non-idle work was delayed, so it is critical even
	// if a momentary MemAvailable sample looks acceptable.
	if pressure.Available <= vpsOptimizerCriticalMemoryAvailable || pressure.AvailablePercent <= 5 || (psiAvailable && fullAvg10 >= 1) {
		pressure.Level = "critical"
	} else if pressure.Available <= vpsOptimizerElevatedMemoryAvailable || pressure.AvailablePercent <= 15 || (psiAvailable && someAvg10 >= 5) {
		pressure.Level = "elevated"
	}
	return pressure
}

func releaseUnusedGoMemory() (before, after uint64) {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	before = stats.HeapReleased
	// FreeOSMemory first completes a GC cycle and then asks the scavenger to
	// return only currently unused Go heap pages. It cannot reclaim live heap,
	// child-process memory, kernel cache, or memory belonging to another app.
	debug.FreeOSMemory()
	runtime.ReadMemStats(&stats)
	return before, stats.HeapReleased
}

func (s *VPSOptimizerService) readSwappiness() (int, error) {
	data, err := s.readFile("/proc/sys/vm/swappiness")
	if err != nil {
		return 0, err
	}
	value, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0, fmt.Errorf("parse vm.swappiness: %w", err)
	}
	return value, nil
}

func (s *VPSOptimizerService) fstabContainsManagedSwap(path string) bool {
	data, err := s.readFile(s.fstabPath)
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == managedFstabLine(path) {
			return true
		}
	}
	return false
}

// persistedSwappiness reads only PHOENIX's dedicated sysctl file. A marker on
// its own is not enough: status reports persistence only when the file contains
// exactly one usable vm.swappiness value.
func (s *VPSOptimizerService) persistedSwappiness() (int, bool, error) {
	data, err := s.readFile(s.sysctlConfigPath)
	if err != nil {
		return 0, false, err
	}
	if !strings.Contains(string(data), vpsOptimizerSysctlMarker) {
		return 0, false, errors.New("sysctl file is not managed by PHOENIX")
	}

	value := 0
	found := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, rawValue, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "vm.swappiness" {
			continue
		}
		parsed, parseErr := strconv.Atoi(strings.TrimSpace(rawValue))
		if parseErr != nil || parsed < 1 || parsed > 100 || found {
			return 0, false, errors.New("PHOENIX sysctl file has an invalid vm.swappiness value")
		}
		value = parsed
		found = true
	}
	if !found {
		return 0, false, errors.New("PHOENIX sysctl file does not set vm.swappiness")
	}
	return value, true, nil
}

// legacyManagedSwapRecovery identifies the exact large recovery file left by
// versions that implemented removal as a rename. It is intentionally limited
// to a validated PHOENIX latest removal point; it never inspects or deletes an
// administrator-owned swap path.
func (s *VPSOptimizerService) legacyManagedSwapRecovery() (bool, uint64, error) {
	latest := s.recoverySlotPath(recoveryLatestSlot)
	point, err := s.readRecoveryPoint(latest)
	if errors.Is(err, os.ErrNotExist) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, err
	}
	if point.Action != "remove_managed_swap" || !point.ManagedSwapExists {
		return false, 0, nil
	}
	info, err := s.lstat(recoverySwapPath(latest))
	if errors.Is(err, os.ErrNotExist) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, fmt.Errorf("inspect legacy managed swap recovery file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return false, 0, errors.New("legacy managed swap recovery path is not a regular file")
	}
	return true, uint64(info.Size()), nil
}

func (s *VPSOptimizerService) managedSwapIsActive(path string) bool {
	data, err := s.readFile("/proc/swaps")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == path {
			return true
		}
	}
	return false
}

// Status gathers only local, read-only information. Missing procfs details are
// represented as warnings so an unsupported environment remains understandable.
func (s *VPSOptimizerService) Status() VPSOptimizerStatus {
	status := VPSOptimizerStatus{
		Platform:       s.goos(),
		Privileged:     s.euid() == 0,
		Swappiness:     VPSOptimizerSwappiness{MinAllowed: 1, MaxAllowed: 100},
		MemoryPressure: VPSOptimizerMemoryPressure{Level: "unknown"},
	}
	if status.Platform != "linux" {
		status.Warnings = append(status.Warnings, "VPS Optimizer supports Linux hosts only.")
		return status
	}
	status.Supported = true
	status.Capabilities.PanelMemoryRelease = true
	status.Distribution, status.Version = s.readOSRelease()

	if manager, ok := s.detectPackageManager(); ok {
		status.PackageManager = manager.definition.name
		status.Capabilities.PackageUpdates = status.Privileged
		status.Capabilities.OperationalTools = status.Privileged
		status.Capabilities.PackageCacheCleanup = status.Privileged
	} else {
		status.Warnings = append(status.Warnings, "No supported package manager was detected.")
	}
	if _, err := s.lookupPath("fstrim"); err == nil {
		status.Capabilities.FilesystemTrim = status.Privileged
	}
	status.Capabilities.ManagedSwap = status.Privileged
	status.Capabilities.Swappiness = status.Privileged

	if data, err := s.readFile("/proc/meminfo"); err == nil {
		memory, swap, parseErr := parseProcMeminfo(data)
		if parseErr != nil {
			status.Warnings = append(status.Warnings, "Memory statistics could not be read from procfs.")
		} else {
			status.Memory, status.Swap = memory, swap
			if psiData, psiErr := s.readFile("/proc/pressure/memory"); psiErr == nil {
				someAvg10, fullAvg10, parsePSIErr := parseMemoryPSI(psiData)
				if parsePSIErr == nil {
					status.MemoryPressure = assessMemoryPressure(memory, true, someAvg10, fullAvg10)
				} else {
					status.MemoryPressure = assessMemoryPressure(memory, false, 0, 0)
				}
			} else {
				status.MemoryPressure = assessMemoryPressure(memory, false, 0, 0)
			}
		}
	} else {
		status.Warnings = append(status.Warnings, "Memory statistics are unavailable on this host.")
	}
	if value, err := s.readSwappiness(); err == nil {
		status.Swappiness.Available = true
		status.Swappiness.Current = value
	} else {
		status.Warnings = append(status.Warnings, "vm.swappiness is unavailable on this host.")
	}
	if value, persisted, err := s.persistedSwappiness(); err == nil && persisted {
		status.Swappiness.Persisted = true
		status.Swappiness.PersistedValue = value
		status.Swappiness.LiveMatchesPersisted = status.Swappiness.Available && status.Swappiness.Current == value
		if !status.Swappiness.LiveMatchesPersisted {
			status.Warnings = append(status.Warnings, "PHOENIX's saved vm.swappiness value does not match the effective kernel value.")
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		status.Warnings = append(status.Warnings, "PHOENIX's vm.swappiness persistence file could not be verified.")
	}

	if gormDB := database.GetDB(); gormDB != nil {
		if sqlDB, dbErr := gormDB.DB(); dbErr == nil {
			pool := sqlDB.Stats()
			status.DatabasePool = VPSOptimizerDatabasePool{
				Available:          true,
				Backend:            database.Dialect(),
				OpenConnections:    pool.OpenConnections,
				InUseConnections:   pool.InUse,
				IdleConnections:    pool.Idle,
				MaxOpenConnections: pool.MaxOpenConnections,
			}
		}
	}

	path := s.managedSwapPath()
	status.ManagedSwap.Path = path
	if info, err := s.lstat(path); err == nil {
		if info.Mode().IsRegular() {
			status.ManagedSwap.Exists = true
			status.ManagedSwap.SizeBytes = uint64(info.Size())
		} else {
			status.Warnings = append(status.Warnings, "The PHOENIX managed swap path exists but is not a regular file.")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		status.Warnings = append(status.Warnings, "The PHOENIX managed swap file could not be inspected.")
	}
	status.ManagedSwap.Active = s.managedSwapIsActive(path)
	status.ManagedSwap.Persisted = s.fstabContainsManagedSwap(path)
	if legacyExists, legacySize, err := s.legacyManagedSwapRecovery(); err == nil {
		status.ManagedSwap.LegacyRecoveryCopy = legacyExists
		status.ManagedSwap.LegacyRecoverySizeBytes = legacySize
	} else {
		status.Warnings = append(status.Warnings, "A legacy PHOENIX managed-swap recovery file could not be verified.")
	}
	status.Recovery = s.recoveryStatus()
	return status
}

func (s *VPSOptimizerService) requireMutableLinux() error {
	if s.goos() != "linux" {
		return errors.New("VPS Optimizer is supported on Linux hosts only")
	}
	if s.euid() != 0 {
		return errors.New("VPS Optimizer requires the panel service to run as root")
	}
	return nil
}

func (s *VPSOptimizerService) requireCommand(command string) (string, error) {
	path, err := s.lookupPath(command)
	if err != nil || path == "" {
		return "", fmt.Errorf("required system utility %q is unavailable", command)
	}
	return path, nil
}

func (s *VPSOptimizerService) runSpecs(timeout time.Duration, specs ...vpsCommandSpec) (string, error) {
	return s.runSpecsWithOutputLimit(timeout, vpsOptimizerMaxResponseOutput, specs...)
}

func (s *VPSOptimizerService) runSpecsWithOutputLimit(timeout time.Duration, maxOutput int, specs ...vpsCommandSpec) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var output strings.Builder
	truncated := false
	appendOutput := func(text string) {
		if text == "" || truncated {
			return
		}
		if output.Len() > 0 {
			text = "\n" + text
		}
		remaining := maxOutput - output.Len()
		if remaining <= 0 {
			truncated = true
			return
		}
		if len(text) > remaining {
			output.WriteString(text[:remaining])
			truncated = true
			return
		}
		output.WriteString(text)
	}
	for _, spec := range specs {
		result, err := s.runCommand(ctx, spec.name, spec.args...)
		appendOutput(strings.TrimSpace(string(result)))
		if ctx.Err() != nil {
			return strings.TrimSpace(output.String()), fmt.Errorf("%s timed out: %w", spec.label, ctx.Err())
		}
		if err != nil {
			return strings.TrimSpace(output.String()), fmt.Errorf("%s failed: %w", spec.label, err)
		}
	}
	if truncated {
		output.WriteString("\n[output truncated]")
	}
	return strings.TrimSpace(output.String()), nil
}

func commandSpecsForPackageAction(manager detectedVPSPackageManager, action string) ([]vpsCommandSpec, error) {
	makeSpec := func(label string, args []string) vpsCommandSpec {
		return vpsCommandSpec{name: manager.executable, args: args, label: label}
	}
	var specs []vpsCommandSpec
	switch action {
	case "update_system":
		if len(manager.definition.update) > 0 {
			specs = append(specs, makeSpec("package metadata refresh", manager.definition.update))
		}
		specs = append(specs, makeSpec("system package update", manager.definition.upgrade))
	case "install_operational_tools":
		if len(manager.definition.update) > 0 {
			specs = append(specs, makeSpec("package metadata refresh", manager.definition.update))
		}
		specs = append(specs, makeSpec("operational tools installation", manager.definition.install))
	case "clean_package_cache":
		specs = append(specs, makeSpec("package cache cleanup", manager.definition.cacheClean))
	default:
		return nil, errors.New("unsupported package-manager operation")
	}
	return specs, nil
}

func (s *VPSOptimizerService) runPackageAction(action string) (*VPSOptimizerActionResult, error) {
	manager, ok := s.detectPackageManager()
	if !ok {
		return nil, errors.New("no supported package manager was detected")
	}
	specs, err := commandSpecsForPackageAction(manager, action)
	if err != nil {
		return nil, err
	}
	output, err := s.runSpecs(20*time.Minute, specs...)
	if err != nil {
		return nil, err
	}
	message := map[string]string{
		"update_system":             "System package update completed.",
		"install_operational_tools": "Operational tools were installed from the configured system repositories.",
		"clean_package_cache":       "Package cache cleanup completed.",
	}[action]
	return &VPSOptimizerActionResult{Action: action, Message: message, Output: output}, nil
}

func (s *VPSOptimizerService) trimFilesystems() (*VPSOptimizerActionResult, error) {
	binary, err := s.requireCommand("fstrim")
	if err != nil {
		return nil, err
	}
	output, err := s.runSpecs(2*time.Minute, vpsCommandSpec{name: binary, args: []string{"--all", "--verbose"}, label: "filesystem trim"})
	if err != nil {
		return nil, err
	}
	return &VPSOptimizerActionResult{Action: "trim_filesystems", Message: "Filesystem discard trim completed.", Output: output}, nil
}

func isAllowedSwapSizeGiB(size int) bool {
	switch size {
	case 1, 2, 4, 8:
		return true
	default:
		return false
	}
}

func escapeFstabField(value string) string {
	return strings.NewReplacer("\\", "\\134", " ", "\\040", "\t", "\\011", "\n", "\\012").Replace(value)
}

func managedFstabLine(path string) string {
	return fmt.Sprintf("%s none swap sw 0 0 %s", escapeFstabField(path), vpsOptimizerFstabMarker)
}

func (s *VPSOptimizerService) updateManagedFstab(path string, enable bool) error {
	data, err := s.readFile(s.fstabPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read fstab: %w", err)
	}
	lines := make([]string, 0)
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		// Only the exact entry created for this panel-managed file is removed.
		// Existing administrator-managed swap entries are never changed.
		if strings.TrimSpace(line) == managedFstabLine(path) {
			continue
		}
		if line != "" || len(data) > 0 {
			lines = append(lines, line)
		}
	}
	if enable {
		lines = append(lines, managedFstabLine(path))
	}
	contents := strings.Join(lines, "\n")
	if contents != "" {
		contents += "\n"
	}
	if err := s.mkdirAll(filepath.Dir(s.fstabPath), 0o755); err != nil {
		return fmt.Errorf("prepare fstab directory: %w", err)
	}
	if err := writeAtomicFile(s.fstabPath, []byte(contents), 0o644); err != nil {
		return fmt.Errorf("persist managed swap entry: %w", err)
	}
	return nil
}

func (s *VPSOptimizerService) restoreSwappinessConfig(previous []byte, wasPresent bool) error {
	if wasPresent {
		return writeAtomicFile(s.sysctlConfigPath, previous, 0o644)
	}
	if err := s.remove(s.sysctlConfigPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// restoreSwappinessAfterFailure leaves neither a misleading persistence file
// nor an unverified live value behind when sysctl rejects or fails to expose a
// requested setting. Both restore operations are fixed commands/files owned by
// PHOENIX; their failures are reported with the original verification failure.
func (s *VPSOptimizerService) restoreSwappinessAfterFailure(binary string, previousLive int, previousConfig []byte, configWasPresent bool, cause error) error {
	configErr := s.restoreSwappinessConfig(previousConfig, configWasPresent)
	_, liveErr := s.runSpecs(30*time.Second, vpsCommandSpec{name: binary, args: []string{"-w", fmt.Sprintf("vm.swappiness=%d", previousLive)}, label: "vm.swappiness rollback"})
	if configErr != nil || liveErr != nil {
		return fmt.Errorf("%w; rollback of the PHOENIX sysctl file or live kernel value also failed (config: %v, kernel: %v)", cause, configErr, liveErr)
	}
	return cause
}

func (s *VPSOptimizerService) setSwappiness(value int) (*VPSOptimizerActionResult, error) {
	if value < 1 || value > 100 {
		return nil, errors.New("swappiness must be an integer from 1 through 100")
	}
	binary, err := s.requireCommand("sysctl")
	if err != nil {
		return nil, err
	}
	previousLive, err := s.readSwappiness()
	if err != nil {
		return nil, fmt.Errorf("read effective vm.swappiness before update: %w", err)
	}
	previousConfig, configErr := s.readFile(s.sysctlConfigPath)
	if configErr != nil && !errors.Is(configErr, os.ErrNotExist) {
		return nil, fmt.Errorf("read existing PHOENIX sysctl file: %w", configErr)
	}
	if configErr == nil && !strings.Contains(string(previousConfig), vpsOptimizerSysctlMarker) {
		return nil, errors.New("refusing to overwrite a sysctl file not managed by PHOENIX")
	}
	if err := s.mkdirAll(filepath.Dir(s.sysctlConfigPath), 0o755); err != nil {
		return nil, fmt.Errorf("prepare sysctl directory: %w", err)
	}
	contents := fmt.Sprintf("%s\n# This is a reclaim preference, not a RAM threshold or memory-balance guarantee.\nvm.swappiness = %d\n", vpsOptimizerSysctlMarker, value)
	if err := writeAtomicFile(s.sysctlConfigPath, []byte(contents), 0o644); err != nil {
		return nil, fmt.Errorf("persist vm.swappiness: %w", err)
	}
	output, runErr := s.runSpecs(30*time.Second, vpsCommandSpec{name: binary, args: []string{"-w", fmt.Sprintf("vm.swappiness=%d", value)}, label: "vm.swappiness update"})
	if runErr != nil {
		return nil, s.restoreSwappinessAfterFailure(binary, previousLive, previousConfig, configErr == nil, runErr)
	}
	effective, readErr := s.readSwappiness()
	if readErr != nil {
		return nil, s.restoreSwappinessAfterFailure(binary, previousLive, previousConfig, configErr == nil, fmt.Errorf("verify effective vm.swappiness after update: %w", readErr))
	}
	if effective != value {
		return nil, s.restoreSwappinessAfterFailure(binary, previousLive, previousConfig, configErr == nil, fmt.Errorf("verify effective vm.swappiness after update: kernel reports %d, wanted %d", effective, value))
	}
	persistedValue, persisted, persistedErr := s.persistedSwappiness()
	if persistedErr != nil || !persisted || persistedValue != value {
		verificationErr := errors.New("verify PHOENIX vm.swappiness persistence after update")
		if persistedErr != nil {
			verificationErr = fmt.Errorf("%w: %v", verificationErr, persistedErr)
		} else if persistedValue != value {
			verificationErr = fmt.Errorf("%w: file contains %d, wanted %d", verificationErr, persistedValue, value)
		}
		return nil, s.restoreSwappinessAfterFailure(binary, previousLive, previousConfig, configErr == nil, verificationErr)
	}
	return &VPSOptimizerActionResult{Action: "set_swappiness", Message: fmt.Sprintf("vm.swappiness was verified at %d and will persist after restart.", value), Output: output}, nil
}

func (s *VPSOptimizerService) createManagedSwap(sizeGiB int) (*VPSOptimizerActionResult, error) {
	if !isAllowedSwapSizeGiB(sizeGiB) {
		return nil, errors.New("managed swap size must be one of 1, 2, 4, or 8 GiB")
	}
	path := s.managedSwapPath()
	if info, err := s.lstat(path); err == nil {
		if info.Mode().IsRegular() {
			return nil, errors.New("the PHOENIX managed swap file already exists; remove it before creating a different size")
		}
		return nil, errors.New("refusing to use a non-regular PHOENIX managed swap path")
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect managed swap path: %w", err)
	}
	if err := s.mkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("prepare managed swap directory: %w", err)
	}

	var allocation vpsCommandSpec
	if fallocate, err := s.requireCommand("fallocate"); err == nil {
		allocation = vpsCommandSpec{name: fallocate, args: []string{"-l", fmt.Sprintf("%dG", sizeGiB), path}, label: "swap file allocation"}
	} else {
		dd, ddErr := s.requireCommand("dd")
		if ddErr != nil {
			return nil, errors.New("neither fallocate nor dd is available to create a managed swap file")
		}
		allocation = vpsCommandSpec{name: dd, args: []string{"if=/dev/zero", "of=" + path, "bs=1M", fmt.Sprintf("count=%d", sizeGiB*1024), "status=none"}, label: "swap file allocation"}
	}
	mkswap, err := s.requireCommand("mkswap")
	if err != nil {
		return nil, err
	}
	swapon, err := s.requireCommand("swapon")
	if err != nil {
		return nil, err
	}
	swapoff, err := s.requireCommand("swapoff")
	if err != nil {
		return nil, err
	}

	created := false
	active := false
	complete := false
	defer func() {
		if !complete {
			if active {
				_, _ = s.runSpecs(30*time.Second, vpsCommandSpec{name: swapoff, args: []string{path}, label: "managed swap rollback"})
			}
			if created {
				_ = s.remove(path)
			}
		}
	}()

	// Allocation can create a partial file before reporting an error, so mark it
	// for cleanup before invoking the fixed allocator.
	created = true
	output, err := s.runSpecs(2*time.Minute, allocation)
	if err != nil {
		return nil, err
	}
	if err := s.chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("secure managed swap file: %w", err)
	}
	formatOutput, err := s.runSpecs(30*time.Second, vpsCommandSpec{name: mkswap, args: []string{path}, label: "swap file format"})
	if err != nil {
		return nil, err
	}
	if formatOutput != "" {
		output = strings.TrimSpace(output + "\n" + formatOutput)
	}
	enableOutput, err := s.runSpecs(30*time.Second, vpsCommandSpec{name: swapon, args: []string{path}, label: "swap activation"})
	if err != nil {
		return nil, err
	}
	active = true
	if enableOutput != "" {
		output = strings.TrimSpace(output + "\n" + enableOutput)
	}
	if err := s.updateManagedFstab(path, true); err != nil {
		return nil, fmt.Errorf("activate managed swap persistently: %w", err)
	}
	complete = true
	return &VPSOptimizerActionResult{Action: "create_managed_swap", Message: fmt.Sprintf("Created and activated %d GiB of PHOENIX-managed swap.", sizeGiB), Output: output}, nil
}

func (s *VPSOptimizerService) restoreManagedSwapRemovalFailure(recoveryDir string, cause error) error {
	point, readErr := s.readRecoveryPoint(recoveryDir)
	if readErr != nil {
		return fmt.Errorf("%w; read the recovery point to restore the managed swap: %v", cause, readErr)
	}
	if _, restoreErr := s.restoreRecoveryPoint(point, recoveryDir); restoreErr != nil {
		return fmt.Errorf("%w; restore the managed swap after the failed removal: %v", cause, restoreErr)
	}
	return cause
}

// removeManagedSwap deletes the PHOENIX-owned file rather than renaming it
// into recovery. A multi-GiB swap file must not be retained invisibly after an
// operator selected removal. The pre-change point remains an audit/config
// record, but is deliberately non-reversible because deleted capacity cannot
// be safely restored without creating a new swap file.
func (s *VPSOptimizerService) removeManagedSwap(recoveryDir string, removedLegacyRecoveryCopy bool) (*VPSOptimizerActionResult, error) {
	path := s.managedSwapPath()
	info, err := s.lstat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("inspect managed swap path: %w", err)
	}
	if err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("refusing to remove a non-regular PHOENIX managed swap path")
	}
	output := ""
	if s.managedSwapIsActive(path) {
		swapoff, lookupErr := s.requireCommand("swapoff")
		if lookupErr != nil {
			return nil, lookupErr
		}
		output, err = s.runSpecs(30*time.Second, vpsCommandSpec{name: swapoff, args: []string{path}, label: "managed swap deactivation"})
		if err != nil {
			return nil, err
		}
	}
	if err := s.updateManagedFstab(path, false); err != nil {
		return nil, s.restoreManagedSwapRemovalFailure(recoveryDir, fmt.Errorf("remove PHOENIX managed swap boot entry: %w", err))
	}
	if info != nil {
		if err := s.remove(path); err != nil {
			return nil, s.restoreManagedSwapRemovalFailure(recoveryDir, fmt.Errorf("delete PHOENIX managed swap file: %w", err))
		}
	}
	message := "PHOENIX-managed swap was deactivated, removed from boot configuration, and deleted. Its disk space has been reclaimed."
	if info == nil {
		message = "The PHOENIX-managed swap boot entry was removed; no managed swap file was present."
	}
	if removedLegacyRecoveryCopy {
		message += " A legacy PHOENIX recovery copy was also deleted to reclaim its disk space."
	}
	return &VPSOptimizerActionResult{Action: "remove_managed_swap", Message: message, Output: output}, nil
}

func validateVPSOptimizerAction(request VPSOptimizerActionRequest) error {
	switch request.Action {
	case "update_system", "install_operational_tools", "clean_package_cache", "trim_filesystems", "create_managed_swap", "remove_managed_swap", "release_panel_memory", "rollback_latest":
	case "set_swappiness":
		if request.Swappiness == nil {
			return errors.New("swappiness is required for this action")
		}
		if *request.Swappiness < 1 || *request.Swappiness > 100 {
			return errors.New("swappiness must be an integer from 1 through 100")
		}
	default:
		return errors.New("unsupported VPS Optimizer action")
	}
	if request.Action == "create_managed_swap" {
		if request.SwapSizeGiB == nil {
			return errors.New("swapSizeGiB is required for this action")
		}
		if !isAllowedSwapSizeGiB(*request.SwapSizeGiB) {
			return errors.New("managed swap size must be one of 1, 2, 4, or 8 GiB")
		}
	}
	return nil
}

// Run executes exactly one fixed optimizer action. Holding a single lock keeps
// package managers, swap activation, fstab writes, and recovery point updates
// from racing each other. Every ordinary mutation first captures a local,
// durable recovery point; rollback itself first snapshots the current state.
func (s *VPSOptimizerService) Run(request VPSOptimizerActionRequest) (*VPSOptimizerActionResult, error) {
	s.actionMu.Lock()
	defer s.actionMu.Unlock()
	if err := validateVPSOptimizerAction(request); err != nil {
		return nil, err
	}
	if request.Action == "release_panel_memory" {
		if s.goos() != "linux" {
			return nil, errors.New("VPS Optimizer is supported on Linux hosts only")
		}
		before, after := s.releaseGoMemory()
		return &VPSOptimizerActionResult{
			Action:  request.Action,
			Message: "The panel asked Go to return unused heap pages to the OS. It did not restart or directly manage Xray or any other process.",
			Output:  fmt.Sprintf("Go runtime HeapReleased: %d bytes -> %d bytes.", before, after),
		}, nil
	}
	if err := s.requireMutableLinux(); err != nil {
		return nil, err
	}
	if request.Action == "rollback_latest" {
		return s.rollbackLatestRecoveryPoint()
	}

	// Older releases renamed a removed file into the latest recovery slot. The
	// next explicit removal supersedes that slot and reclaims the old file too;
	// detect it first so the operator receives a truthful result message.
	legacyRecoveryCopy := false
	if request.Action == "remove_managed_swap" {
		var legacyErr error
		legacyRecoveryCopy, _, legacyErr = s.legacyManagedSwapRecovery()
		if legacyErr != nil {
			return nil, fmt.Errorf("inspect legacy managed swap recovery file: %w", legacyErr)
		}
	}

	recoveryDir, _, err := s.createLatestRecoveryPoint(request.Action)
	if err != nil {
		return nil, fmt.Errorf("create pre-change recovery point: %w", err)
	}

	switch request.Action {
	case "update_system", "install_operational_tools", "clean_package_cache":
		return s.runPackageAction(request.Action)
	case "trim_filesystems":
		return s.trimFilesystems()
	case "set_swappiness":
		return s.setSwappiness(*request.Swappiness)
	case "create_managed_swap":
		return s.createManagedSwap(*request.SwapSizeGiB)
	case "remove_managed_swap":
		return s.removeManagedSwap(recoveryDir, legacyRecoveryCopy)
	default:
		return nil, errors.New("unsupported VPS Optimizer action")
	}
}
