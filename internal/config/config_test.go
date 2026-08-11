package config

import (
	"testing"
	"time"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr bool
	}{
		{
			name:    "valid defaults",
			cfg:     Config{Interval: 5 * time.Second, LogLevel: "info"},
			wantErr: false,
		},
		{
			name:    "interval too short",
			cfg:     Config{Interval: 500 * time.Millisecond, LogLevel: "info"},
			wantErr: true,
		},
		{
			name:    "exactly 1s is fine",
			cfg:     Config{Interval: time.Second, LogLevel: "info"},
			wantErr: false,
		},
		{
			name:    "unknown log level",
			cfg:     Config{Interval: 5 * time.Second, LogLevel: "verbose"},
			wantErr: true,
		},
		{
			name:    "debug log level is valid",
			cfg:     Config{Interval: 5 * time.Second, LogLevel: "debug"},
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
