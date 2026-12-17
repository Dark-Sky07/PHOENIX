package service

import (
	"os"
	"strings"
	"testing"
)

func TestVPSOptimizerRollbackKeepsSafetyPointAndRestoresSysctl(t *testing.T) {
	svc, _ := newTestVPSOptimizer(t)
	svc.lookupPath = func(name string) (string, error) {
		if name == "sysctl" {
			return "/usr/sbin/sysctl", nil
		}
		return "", os.ErrNotExist
	}

	first := 30
	if _, err := svc.Run(VPSOptimizerActionRequest{Action: "set_swappiness", Swappiness: &first}); err != nil {
		t.Fatal(err)
	}
	second := 60
	if _, err := svc.Run(VPSOptimizerActionRequest{Action: "set_swappiness", Swappiness: &second}); err != nil {
		t.Fatal(err)
	}

	result, err := svc.Run(VPSOptimizerActionRequest{Action: "rollback_latest"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Action != "rollback_latest" {
		t.Fatalf("action = %q", result.Action)
	}
	contents, err := os.ReadFile(svc.sysctlConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(contents), "vm.swappiness = 30") {
		t.Fatalf("rollback did not restore prior PHOENIX sysctl file: %q", contents)
	}
	if recovery := svc.recoveryStatus(); !recovery.Available || !recovery.RollbackAvailable || recovery.Action != "rollback_latest" {
		t.Fatalf("rollback safety point = %#v", recovery)
	}
}

func TestVPSOptimizerRollbackSafetyPointPreservesCreatedSwap(t *testing.T) {
	svc, _ := newTestVPSOptimizer(t)
	svc.lookupPath = func(name string) (string, error) {
		if name == "sysctl" {
			return "/usr/sbin/sysctl", nil
		}
		return "", os.ErrNotExist
	}
	if err := os.WriteFile(svc.fstabPath, []byte("UUID=existing / ext4 defaults 0 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.createLatestRecoveryPoint("create_managed_swap"); err != nil {
		t.Fatal(err)
	}

	path := svc.managedSwapPath()
	const contents = "managed swap contents"
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := svc.updateManagedFstab(path, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.rollbackLatestRecoveryPoint(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("managed swap after create rollback = %v, want absent", err)
	}

	if _, err := svc.rollbackLatestRecoveryPoint(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != contents {
		t.Fatalf("managed swap contents = %q, want %q", data, contents)
	}
	if !svc.fstabContainsManagedSwap(path) {
		t.Fatal("managed swap fstab entry was not restored from rollback safety point")
	}
}

func TestVPSOptimizerRejectsRollbackForPackageRecoveryPoint(t *testing.T) {
	svc, _ := newTestVPSOptimizer(t)
	svc.lookupPath = func(name string) (string, error) {
		switch name {
		case "apt-get":
			return "/usr/bin/apt-get", nil
		case "dpkg-query":
			return "/usr/bin/dpkg-query", nil
		default:
			return "", os.ErrNotExist
		}
	}
	if _, err := svc.Run(VPSOptimizerActionRequest{Action: "clean_package_cache"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Run(VPSOptimizerActionRequest{Action: "rollback_latest"}); err == nil || !strings.Contains(err.Error(), "no safe generic inverse") {
		t.Fatalf("package rollback error = %v", err)
	}
}
