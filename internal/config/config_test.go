package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	base := Default()
	makeCfg := func(interval time.Duration, level string) Config {
		c := base
		c.Interval = interval
		c.LogLevel = level
		return c
	}

	tests := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{
			name:    "valid defaults",
			cfg:     makeCfg(5*time.Second, "info"),
			wantErr: false,
		},
		{
			name:    "interval too short",
			cfg:     makeCfg(500*time.Millisecond, "info"),
			wantErr: true,
		},
		{
			name:    "exactly 1s is fine",
			cfg:     makeCfg(time.Second, "info"),
			wantErr: false,
		},
		{
			name:    "unknown log level",
			cfg:     makeCfg(5*time.Second, "verbose"),
			wantErr: true,
		},
		{
			name:    "debug log level is valid",
			cfg:     makeCfg(5*time.Second, "debug"),
			wantErr: false,
		},
	}

	for _, tt := range tests {

		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestConfigTOMLRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	orig := Default()
	orig.Interval = 12 * time.Second
	orig.PHashThreshold = 14
	orig.RetentionDays = 60
	orig.ExcludedApps = []string{"1password", "keepassxc"}
	orig.ExcludedTitles = []string{"incognito"}
	orig.SyncDuration()

	if err := SaveFile(path, orig); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}

	loaded, err := LoadFile(path, Default())
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}

	if loaded.Interval != 12*time.Second {
		t.Errorf("Interval = %v, want 12s", loaded.Interval)
	}
	if loaded.PHashThreshold != 14 {
		t.Errorf("PHashThreshold = %d, want 14", loaded.PHashThreshold)
	}
	if loaded.RetentionDays != 60 {
		t.Errorf("RetentionDays = %d, want 60", loaded.RetentionDays)
	}
	if len(loaded.ExcludedApps) != 2 || loaded.ExcludedApps[1] != "keepassxc" {
		t.Errorf("ExcludedApps = %v", loaded.ExcludedApps)
	}
	if err := loaded.Validate(); err != nil {
		t.Errorf("loaded config invalid: %v", err)
	}
}
