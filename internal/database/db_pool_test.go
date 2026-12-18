package database

import (
	"testing"
	"time"
)

func TestDefaultDBPoolSettingsBoundsPostgresIdleFootprint(t *testing.T) {
	maxOpen, maxIdle, maxIdleTime := defaultDBPoolSettings("postgres")
	if maxOpen != 25 || maxIdle != 8 || maxIdleTime != 5*time.Minute {
		t.Fatalf("PostgreSQL pool = (%d, %d, %s), want (25, 8, 5m)", maxOpen, maxIdle, maxIdleTime)
	}
}

func TestDefaultDBPoolSettingsPreservesSQLiteDefaults(t *testing.T) {
	maxOpen, maxIdle, maxIdleTime := defaultDBPoolSettings("sqlite")
	if maxOpen != 8 || maxIdle != 4 || maxIdleTime != 30*time.Minute {
		t.Fatalf("SQLite pool = (%d, %d, %s), want (8, 4, 30m)", maxOpen, maxIdle, maxIdleTime)
	}
}
