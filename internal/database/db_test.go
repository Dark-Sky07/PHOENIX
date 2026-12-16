package database

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Dark-Sky07/phoenix/internal/database/model"
)

func TestEnsureResellerTrafficArchiveTransferKeyRepairsLegacySchema(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dir)
	if err := InitDB(filepath.Join(dir, "x-ui.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = CloseDB() })

	archive := &model.ResellerTrafficArchive{}
	const transferKeyIndex = "idx_reseller_traffic_archives_transfer_key"
	if err := GetDB().Migrator().DropIndex(archive, transferKeyIndex); err != nil {
		t.Fatalf("remove transfer key index: %v", err)
	}
	if err := GetDB().Migrator().DropColumn(archive, "transfer_key"); err != nil {
		t.Fatalf("remove transfer key column: %v", err)
	}
	if GetDB().Migrator().HasColumn(archive, "transfer_key") || GetDB().Migrator().HasIndex(archive, transferKeyIndex) {
		t.Fatal("legacy archive schema still has the transfer replay column or index")
	}

	if err := ensureResellerTrafficArchiveTransferKey(); err != nil {
		t.Fatalf("repair transfer replay schema: %v", err)
	}
	if !GetDB().Migrator().HasColumn(archive, "transfer_key") {
		t.Fatal("transfer replay column was not restored")
	}
	if !GetDB().Migrator().HasIndex(archive, transferKeyIndex) {
		t.Fatal("transfer replay index was not restored")
	}
	if err := ensureResellerTrafficArchiveTransferKey(); err != nil {
		t.Fatalf("idempotent transfer replay schema repair: %v", err)
	}
}

func TestIsConcurrentSchemaChangeErr(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"catalog race", errors.New(`ERROR: duplicate key value violates unique constraint "pg_type_typname_nsp_index" (SQLSTATE 23505)`), true},
		{"index race", errors.New(`ERROR: duplicate key value violates unique constraint "pg_index_indexrelid_index" (SQLSTATE 23505)`), true},
		{"data duplicate", errors.New(`ERROR: duplicate key value violates unique constraint "users_pkey" (SQLSTATE 23505)`), false},
		{"other failure", errors.New("connection refused"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isConcurrentSchemaChangeErr(tc.err); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
