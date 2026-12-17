package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	vpsOptimizerRecoveryDirName = "vps-optimizer-recovery"
	recoveryLatestSlot          = "latest"
	recoveryRollbackSafetySlot  = "rollback-safety"
)

// VPSOptimizerRecoveryStatus deliberately exposes only the latest local
// recovery point. It is not a full-disk/VM snapshot: package upgrades and
// filesystem trim cannot be safely reversed by a generic Linux panel.
type VPSOptimizerRecoveryStatus struct {
	Available         bool   `json:"available"`
	Action            string `json:"action,omitempty"`
	CreatedAt         int64  `json:"createdAt,omitempty"`
	RollbackAvailable bool   `json:"rollbackAvailable"`
	RollbackReason    string `json:"rollbackReason,omitempty"`
	PackageManifest   bool   `json:"packageManifest"`
}

type vpsOptimizerRecoveryPoint struct {
	Action                 string `json:"action"`
	CreatedAt              int64  `json:"createdAt"`
	FstabPresent           bool   `json:"fstabPresent"`
	SysctlConfigPresent    bool   `json:"sysctlConfigPresent"`
	SwappinessAvailable    bool   `json:"swappinessAvailable"`
	Swappiness             int    `json:"swappiness"`
	ManagedSwapExists      bool   `json:"managedSwapExists"`
	ManagedSwapActive      bool   `json:"managedSwapActive"`
	PackageManifestPresent bool   `json:"packageManifestPresent"`
	RollbackAvailable      bool   `json:"rollbackAvailable"`
	RollbackReason         string `json:"rollbackReason,omitempty"`
}

func (s *VPSOptimizerService) recoveryRoot() string {
	return filepath.Join(s.dataDir(), vpsOptimizerRecoveryDirName)
}

func (s *VPSOptimizerService) recoverySlotPath(slot string) string {
	return filepath.Join(s.recoveryRoot(), slot)
}

func recoveryMetadataPath(dir string) string { return filepath.Join(dir, "recovery.json") }
func recoveryFstabPath(dir string) string    { return filepath.Join(dir, "fstab.backup") }
func recoverySysctlPath(dir string) string   { return filepath.Join(dir, "sysctl.backup") }
func recoverySwapPath(dir string) string     { return filepath.Join(dir, "managed-swap") }
func recoveryManifestPath(dir string) string { return filepath.Join(dir, "packages.manifest") }

func actionHasSafeAutomaticRollback(action string) (bool, string) {
	switch action {
	case "set_swappiness", "create_managed_swap", "rollback_latest":
		return true, ""
	case "remove_managed_swap":
		return false, "Managed swap removal is intentionally destructive: the PHOENIX-managed file is deleted to reclaim its disk space and cannot be restored automatically. Create a new managed swap file explicitly if it is needed again."
	case "update_system", "install_operational_tools":
		return false, "Package versions were recorded, but a generic package rollback can remove dependencies or require versions that are no longer available. Use a provider or VM snapshot for package rollback."
	case "clean_package_cache":
		return false, "Package cache cleanup has no safe generic inverse. The pre-change package manifest was recorded."
	case "trim_filesystems":
		return false, "Filesystem discard trim has no generic inverse. It does not modify live filesystem contents."
	default:
		return false, "No safe automatic rollback is available for this action."
	}
}

func actionNeedsPackageManifest(action string) bool {
	switch action {
	case "update_system", "install_operational_tools", "clean_package_cache":
		return true
	default:
		return false
	}
}

func (s *VPSOptimizerService) readRecoveryPoint(dir string) (vpsOptimizerRecoveryPoint, error) {
	var point vpsOptimizerRecoveryPoint
	data, err := s.readFile(recoveryMetadataPath(dir))
	if err != nil {
		return point, err
	}
	if err := json.Unmarshal(data, &point); err != nil {
		return point, fmt.Errorf("read recovery metadata: %w", err)
	}
	if point.Action == "" || point.CreatedAt <= 0 {
		return point, errors.New("recovery metadata is incomplete")
	}
	return point, nil
}

func (s *VPSOptimizerService) recoveryStatus() VPSOptimizerRecoveryStatus {
	point, err := s.readRecoveryPoint(s.recoverySlotPath(recoveryLatestSlot))
	if err != nil {
		return VPSOptimizerRecoveryStatus{}
	}
	return VPSOptimizerRecoveryStatus{
		Available:         true,
		Action:            point.Action,
		CreatedAt:         point.CreatedAt,
		RollbackAvailable: point.RollbackAvailable,
		RollbackReason:    point.RollbackReason,
		PackageManifest:   point.PackageManifestPresent,
	}
}

func (s *VPSOptimizerService) backupFile(source, destination string) (bool, error) {
	data, err := s.readFile(source)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := writeAtomicFile(destination, data, 0o600); err != nil {
		return false, err
	}
	return true, nil
}

func (s *VPSOptimizerService) packageManifest(manager detectedVPSPackageManager) ([]byte, error) {
	var spec vpsCommandSpec
	switch manager.definition.name {
	case "apt":
		binary, err := s.requireCommand("dpkg-query")
		if err != nil {
			return nil, err
		}
		spec = vpsCommandSpec{name: binary, args: []string{"-W", "-f=${binary:Package}\\t${Version}\\n"}, label: "package manifest snapshot"}
	case "dnf", "yum", "zypper":
		binary, err := s.requireCommand("rpm")
		if err != nil {
			return nil, err
		}
		spec = vpsCommandSpec{name: binary, args: []string{"-qa", "--qf", "%{NAME}\\t%{VERSION}-%{RELEASE}.%{ARCH}\\n"}, label: "package manifest snapshot"}
	case "pacman":
		spec = vpsCommandSpec{name: manager.executable, args: []string{"-Q"}, label: "package manifest snapshot"}
	case "apk":
		spec = vpsCommandSpec{name: manager.executable, args: []string{"info", "-vv"}, label: "package manifest snapshot"}
	default:
		return nil, errors.New("unsupported package manager for recovery manifest")
	}
	output, err := s.runSpecsWithOutputLimit(time.Minute, vpsOptimizerMaxCommandOutput, spec)
	if err != nil {
		return nil, err
	}
	if output == "" {
		return nil, errors.New("package manifest snapshot was empty")
	}
	if strings.Contains(output, "[output truncated]") {
		return nil, errors.New("package manifest exceeds the 2 MiB recovery limit")
	}
	return []byte(output + "\n"), nil
}

func (s *VPSOptimizerService) captureRecoveryPoint(dir, action string) (vpsOptimizerRecoveryPoint, error) {
	point := vpsOptimizerRecoveryPoint{Action: action, CreatedAt: time.Now().UnixMilli()}
	point.RollbackAvailable, point.RollbackReason = actionHasSafeAutomaticRollback(action)

	if err := s.mkdirAll(dir, 0o700); err != nil {
		return point, fmt.Errorf("create recovery directory: %w", err)
	}
	var err error
	if point.FstabPresent, err = s.backupFile(s.fstabPath, recoveryFstabPath(dir)); err != nil {
		return point, fmt.Errorf("back up fstab: %w", err)
	}
	if point.SysctlConfigPresent, err = s.backupFile(s.sysctlConfigPath, recoverySysctlPath(dir)); err != nil {
		return point, fmt.Errorf("back up PHOENIX sysctl settings: %w", err)
	}
	if value, swappinessErr := s.readSwappiness(); swappinessErr == nil {
		point.SwappinessAvailable = true
		point.Swappiness = value
	}
	managedPath := s.managedSwapPath()
	if info, statErr := s.lstat(managedPath); statErr == nil {
		if !info.Mode().IsRegular() {
			return point, errors.New("refusing to back up a non-regular PHOENIX managed swap path")
		}
		point.ManagedSwapExists = true
		point.ManagedSwapActive = s.managedSwapIsActive(managedPath)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return point, fmt.Errorf("inspect managed swap before backup: %w", statErr)
	}

	if actionNeedsPackageManifest(action) {
		manager, ok := s.detectPackageManager()
		if !ok {
			return point, errors.New("no supported package manager was detected for the recovery manifest")
		}
		manifest, manifestErr := s.packageManifest(manager)
		if manifestErr != nil {
			return point, manifestErr
		}
		if err := writeAtomicFile(recoveryManifestPath(dir), manifest, 0o600); err != nil {
			return point, fmt.Errorf("write package manifest snapshot: %w", err)
		}
		point.PackageManifestPresent = true
	}

	metadata, err := json.Marshal(point)
	if err != nil {
		return point, fmt.Errorf("encode recovery metadata: %w", err)
	}
	if err := writeAtomicFile(recoveryMetadataPath(dir), metadata, 0o600); err != nil {
		return point, fmt.Errorf("write recovery metadata: %w", err)
	}
	return point, nil
}

// createRecoverySlot retains the last complete point until a new one was fully
// captured. The service action lock prevents slot replacement races.
func (s *VPSOptimizerService) createRecoverySlot(slot, action string) (string, vpsOptimizerRecoveryPoint, error) {
	root := s.recoveryRoot()
	if err := s.mkdirAll(root, 0o700); err != nil {
		return "", vpsOptimizerRecoveryPoint{}, fmt.Errorf("create recovery root: %w", err)
	}
	pending := filepath.Join(root, "."+slot+".pending")
	if err := s.removeAll(pending); err != nil {
		return "", vpsOptimizerRecoveryPoint{}, fmt.Errorf("clear pending recovery point: %w", err)
	}
	point, err := s.captureRecoveryPoint(pending, action)
	if err != nil {
		_ = s.removeAll(pending)
		return "", point, err
	}
	slotPath := s.recoverySlotPath(slot)
	if err := s.removeAll(slotPath); err != nil {
		_ = s.removeAll(pending)
		return "", point, fmt.Errorf("replace prior recovery point: %w", err)
	}
	if err := s.rename(pending, slotPath); err != nil {
		return "", point, fmt.Errorf("activate recovery point: %w", err)
	}
	return slotPath, point, nil
}

func (s *VPSOptimizerService) createLatestRecoveryPoint(action string) (string, vpsOptimizerRecoveryPoint, error) {
	// A new action intentionally supersedes a previous latest point. This keeps
	// recovery bounded and makes the UI's rollback semantics unambiguous.
	_ = s.removeAll(s.recoverySlotPath(recoveryRollbackSafetySlot))
	return s.createRecoverySlot(recoveryLatestSlot, action)
}

func (s *VPSOptimizerService) restoreRecoveryFile(snapshotPath, target string, wasPresent bool) error {
	if !wasPresent {
		if err := s.remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := s.readFile(snapshotPath)
	if err != nil {
		return err
	}
	if err := s.mkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return writeAtomicFile(target, data, 0o644)
}

// preserveManagedSwapForRecovery moves an existing managed swap file into an
// already-created recovery slot when the next restore will remove that file.
// It never copies a multi-GiB swap file. If the file was active, it is first
// deactivated and will be reactivated when this recovery point is restored.
func (s *VPSOptimizerService) preserveManagedSwapForRecovery(point vpsOptimizerRecoveryPoint, recoveryDir string) error {
	if !point.ManagedSwapExists {
		return nil
	}
	path := s.managedSwapPath()
	info, err := s.lstat(path)
	if err != nil {
		return fmt.Errorf("inspect managed swap for recovery: %w", err)
	}
	if !info.Mode().IsRegular() {
		return errors.New("refusing to preserve a non-regular PHOENIX managed swap path")
	}
	backupPath := recoverySwapPath(recoveryDir)
	if _, err := s.lstat(backupPath); err == nil {
		return errors.New("managed swap recovery backup path is unexpectedly occupied")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect managed swap recovery backup path: %w", err)
	}

	deactivated := false
	if s.managedSwapIsActive(path) {
		swapoff, err := s.requireCommand("swapoff")
		if err != nil {
			return err
		}
		if _, err := s.runSpecs(30*time.Second, vpsCommandSpec{name: swapoff, args: []string{path}, label: "managed swap recovery backup"}); err != nil {
			return err
		}
		deactivated = true
	}
	if err := s.rename(path, backupPath); err != nil {
		if deactivated {
			if swapon, lookupErr := s.requireCommand("swapon"); lookupErr == nil {
				_, _ = s.runSpecs(30*time.Second, vpsCommandSpec{name: swapon, args: []string{path}, label: "managed swap recovery restore"})
			}
		}
		return fmt.Errorf("preserve managed swap for recovery: %w", err)
	}
	return nil
}

func (s *VPSOptimizerService) restoreManagedSwap(point vpsOptimizerRecoveryPoint, recoveryDir string) error {
	path := s.managedSwapPath()
	if !point.ManagedSwapExists {
		if s.managedSwapIsActive(path) {
			swapoff, err := s.requireCommand("swapoff")
			if err != nil {
				return err
			}
			if _, err := s.runSpecs(30*time.Second, vpsCommandSpec{name: swapoff, args: []string{path}, label: "managed swap rollback"}); err != nil {
				return err
			}
		}
		if err := s.remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove newly created managed swap: %w", err)
		}
		return nil
	}

	backupPath := recoverySwapPath(recoveryDir)
	if _, err := s.lstat(backupPath); err == nil {
		if _, existsErr := s.lstat(path); existsErr == nil {
			return errors.New("cannot restore managed swap because its current path is occupied")
		} else if !errors.Is(existsErr, os.ErrNotExist) {
			return fmt.Errorf("inspect current managed swap path: %w", existsErr)
		}
		if err := s.rename(backupPath, path); err != nil {
			return fmt.Errorf("restore managed swap file: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect backed-up managed swap: %w", err)
	}
	if point.ManagedSwapActive && !s.managedSwapIsActive(path) {
		swapon, err := s.requireCommand("swapon")
		if err != nil {
			return err
		}
		if _, err := s.runSpecs(30*time.Second, vpsCommandSpec{name: swapon, args: []string{path}, label: "managed swap rollback activation"}); err != nil {
			return err
		}
	}
	return nil
}

func (s *VPSOptimizerService) restoreRecoveryPoint(point vpsOptimizerRecoveryPoint, dir string) (string, error) {
	if err := s.restoreManagedSwap(point, dir); err != nil {
		return "", err
	}
	if err := s.restoreRecoveryFile(recoveryFstabPath(dir), s.fstabPath, point.FstabPresent); err != nil {
		return "", fmt.Errorf("restore fstab: %w", err)
	}
	if err := s.restoreRecoveryFile(recoverySysctlPath(dir), s.sysctlConfigPath, point.SysctlConfigPresent); err != nil {
		return "", fmt.Errorf("restore PHOENIX sysctl file: %w", err)
	}
	if point.SwappinessAvailable {
		binary, err := s.requireCommand("sysctl")
		if err != nil {
			return "", err
		}
		output, err := s.runSpecs(30*time.Second, vpsCommandSpec{name: binary, args: []string{"-w", fmt.Sprintf("vm.swappiness=%d", point.Swappiness)}, label: "swappiness rollback"})
		if err != nil {
			return output, err
		}
		return output, nil
	}
	return "", nil
}

func (s *VPSOptimizerService) rollbackLatestRecoveryPoint() (*VPSOptimizerActionResult, error) {
	latest := s.recoverySlotPath(recoveryLatestSlot)
	point, err := s.readRecoveryPoint(latest)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("no VPS Optimizer recovery point is available")
		}
		return nil, err
	}
	if !point.RollbackAvailable {
		return nil, errors.New(point.RollbackReason)
	}

	safety, safetyPoint, err := s.createRecoverySlot(recoveryRollbackSafetySlot, "rollback_latest")
	if err != nil {
		return nil, fmt.Errorf("back up current state before rollback: %w", err)
	}

	// Most actions leave a managed swap file untouched, so its existing path is
	// already the correct recovery source. A create-swap rollback is different:
	// restoring its latest point removes the newly created file. Move that file
	// into the safety slot first so a second rollback can restore it.
	preservedCurrentSwap := !point.ManagedSwapExists && safetyPoint.ManagedSwapExists
	if preservedCurrentSwap {
		if err := s.preserveManagedSwapForRecovery(safetyPoint, safety); err != nil {
			return nil, fmt.Errorf("preserve current managed swap before rollback: %w", err)
		}
	}
	output, err := s.restoreRecoveryPoint(point, latest)
	if err != nil {
		if preservedCurrentSwap {
			_, _ = s.restoreRecoveryPoint(safetyPoint, safety)
		}
		return nil, fmt.Errorf("restore latest recovery point: %w", err)
	}
	if err := s.removeAll(latest); err != nil {
		return nil, fmt.Errorf("finalize restored recovery point: %w", err)
	}
	if err := s.rename(safety, latest); err != nil {
		return nil, fmt.Errorf("retain pre-rollback recovery point: %w", err)
	}
	return &VPSOptimizerActionResult{Action: "rollback_latest", Message: "Restored the latest reversible VPS Optimizer recovery point.", Output: output}, nil
}
