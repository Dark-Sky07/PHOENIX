package database

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureSQLiteDatabaseDirRejectsSharedParents(t *testing.T) {
	shared := os.TempDir()
	before, err := os.Stat(shared)
	if err != nil {
		t.Fatalf("stat temporary directory: %v", err)
	}
	if err := ensureSQLiteDatabaseDir(filepath.Join(shared, "x-ui.db")); err == nil {
		t.Fatal("shared temporary directory was accepted as a database parent")
	}
	after, err := os.Stat(shared)
	if err != nil {
		t.Fatalf("stat temporary directory after rejection: %v", err)
	}
	if after.Mode().Perm() != before.Mode().Perm() {
		t.Fatalf("shared temporary directory mode changed from %o to %o", before.Mode().Perm(), after.Mode().Perm())
	}
}

func TestEnsureSQLiteDatabaseDirUsesOwnerOnlyPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "panel-data")
	if err := ensureSQLiteDatabaseDir(filepath.Join(dir, "x-ui.db")); err != nil {
		t.Fatalf("create database directory: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat created directory: %v", err)
	}
	if info.Mode().Perm() != 0700 {
		t.Fatalf("created directory mode = %o, want 700", info.Mode().Perm())
	}

	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatalf("loosen directory permissions: %v", err)
	}
	if err := ensureSQLiteDatabaseDir(filepath.Join(dir, "x-ui.db")); err != nil {
		t.Fatalf("secure existing database directory: %v", err)
	}
	info, err = os.Stat(dir)
	if err != nil {
		t.Fatalf("stat secured directory: %v", err)
	}
	if info.Mode().Perm() != 0700 {
		t.Fatalf("existing directory mode = %o, want repaired 700", info.Mode().Perm())
	}
}
