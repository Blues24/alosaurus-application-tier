package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var allConfigKeys = []string{
	"DB_DSN",
	"WS_INTERNAL_URL",
	"INTERNAL_SECRET",
	"HTTP_PORT",
	"WEBHOOK_TIMEOUT_MS",
	"ANTI_SNIPE_SECONDS",
	"SETTLE_INTERVAL_SECONDS",
	"PLATFORM_FEE_PCT",
	"DEFAULT_TAX_ID",
	"DEFAULT_METODE_ID",
}

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, k := range allConfigKeys {
		prev, had := os.LookupEnv(k)
		if err := os.Unsetenv(k); err != nil {
			t.Fatalf("unset %s: %v", k, err)
		}
		t.Cleanup(func() {
			if had {
				_ = os.Setenv(k, prev)
			} else {
				_ = os.Unsetenv(k)
			}
		})
	}
}

func chdirTemp(t *testing.T, dir string) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir %s: %v", dir, err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(orig)
	})
}

func TestLoad_Defaults(t *testing.T) {
	clearConfigEnv(t)
	chdirTemp(t, t.TempDir())

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.DSN != "root:root@tcp(127.0.0.1:3306)/alosaurus?parseTime=true&timeout=5s" {
		t.Errorf("DSN = %q", cfg.DSN)
	}
	if cfg.WSInternalURL != "http://127.0.0.1:8080" {
		t.Errorf("WSInternalURL = %q", cfg.WSInternalURL)
	}
	if cfg.InternalSecret != "dev-secret" {
		t.Errorf("InternalSecret = %q", cfg.InternalSecret)
	}
	if cfg.HTTPPort != 8081 {
		t.Errorf("HTTPPort = %d, want 8081", cfg.HTTPPort)
	}
	if cfg.WebhookTimeoutMS != 2000 {
		t.Errorf("WebhookTimeoutMS = %d, want 2000", cfg.WebhookTimeoutMS)
	}
	if cfg.AntiSnipeSeconds != 30 {
		t.Errorf("AntiSnipeSeconds = %d, want 30", cfg.AntiSnipeSeconds)
	}
	if cfg.SettleIntervalSecs != 5 {
		t.Errorf("SettleIntervalSecs = %d, want 5", cfg.SettleIntervalSecs)
	}
	if cfg.PlatformFeePct != 0.05 {
		t.Errorf("PlatformFeePct = %v, want 0.05", cfg.PlatformFeePct)
	}
	if cfg.DefaultTaxID != 3 {
		t.Errorf("DefaultTaxID = %d, want 3", cfg.DefaultTaxID)
	}
	if cfg.DefaultMetodeID != 1 {
		t.Errorf("DefaultMetodeID = %d, want 1", cfg.DefaultMetodeID)
	}
}

func TestLoad_DotEnvAndNoOverride(t *testing.T) {
	clearConfigEnv(t)
	dir := t.TempDir()
	chdirTemp(t, dir)

	// Pre-set HTTP_PORT; .env must not override existing env vars.
	t.Setenv("HTTP_PORT", "9090")

	dotEnv := strings.Join([]string{
		"",
		"   # comment line",
		"#another comment",
		"malformed_no_equals",
		"=missing_key",
		"  HTTP_PORT = 7777  ",
		"  DB_DSN = user:pass@tcp(localhost:3306)/db  ",
		"  INTERNAL_SECRET = super-secret  ",
		"  WS_INTERNAL_URL = http://ws.local:8080  ",
		"  PLATFORM_FEE_PCT = 0.075  ",
		"  DEFAULT_TAX_ID = 5  ",
		"  DEFAULT_METODE_ID = 2  ",
	}, "\n")
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(dotEnv), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.HTTPPort != 9090 {
		t.Errorf("HTTPPort = %d, want 9090 (existing env must not be overridden)", cfg.HTTPPort)
	}
	if cfg.DSN != "user:pass@tcp(localhost:3306)/db" {
		t.Errorf("DSN = %q", cfg.DSN)
	}
	if cfg.InternalSecret != "super-secret" {
		t.Errorf("InternalSecret = %q", cfg.InternalSecret)
	}
	if cfg.WSInternalURL != "http://ws.local:8080" {
		t.Errorf("WSInternalURL = %q", cfg.WSInternalURL)
	}
	if cfg.PlatformFeePct != 0.075 {
		t.Errorf("PlatformFeePct = %v, want 0.075", cfg.PlatformFeePct)
	}
	if cfg.DefaultTaxID != 5 {
		t.Errorf("DefaultTaxID = %d, want 5", cfg.DefaultTaxID)
	}
	if cfg.DefaultMetodeID != 2 {
		t.Errorf("DefaultMetodeID = %d, want 2", cfg.DefaultMetodeID)
	}
}

func TestLoad_ValidationErrors(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{
			name:    "empty DB_DSN",
			env:     map[string]string{"DB_DSN": ""},
			wantErr: "DB_DSN is required",
		},
		{
			name:    "malformed HTTP_PORT",
			env:     map[string]string{"HTTP_PORT": "abc"},
			wantErr: "HTTP_PORT: invalid integer",
		},
		{
			name:    "malformed WEBHOOK_TIMEOUT_MS",
			env:     map[string]string{"WEBHOOK_TIMEOUT_MS": "nope"},
			wantErr: "WEBHOOK_TIMEOUT_MS: invalid integer",
		},
		{
			name:    "malformed ANTI_SNIPE_SECONDS",
			env:     map[string]string{"ANTI_SNIPE_SECONDS": "1.5"},
			wantErr: "ANTI_SNIPE_SECONDS: invalid integer",
		},
		{
			name:    "malformed SETTLE_INTERVAL_SECONDS",
			env:     map[string]string{"SETTLE_INTERVAL_SECONDS": "xyz"},
			wantErr: "SETTLE_INTERVAL_SECONDS: invalid integer",
		},
		{
			name:    "malformed DEFAULT_TAX_ID",
			env:     map[string]string{"DEFAULT_TAX_ID": "bad"},
			wantErr: "DEFAULT_TAX_ID: invalid integer",
		},
		{
			name:    "malformed DEFAULT_METODE_ID",
			env:     map[string]string{"DEFAULT_METODE_ID": "bad"},
			wantErr: "DEFAULT_METODE_ID: invalid integer",
		},
		{
			name:    "malformed PLATFORM_FEE_PCT",
			env:     map[string]string{"PLATFORM_FEE_PCT": "bad"},
			wantErr: "PLATFORM_FEE_PCT: invalid float",
		},
		{
			name:    "HTTP_PORT zero",
			env:     map[string]string{"HTTP_PORT": "0"},
			wantErr: "HTTP_PORT must be 1..65535",
		},
		{
			name:    "HTTP_PORT above max",
			env:     map[string]string{"HTTP_PORT": "65536"},
			wantErr: "HTTP_PORT must be 1..65535",
		},
		{
			name:    "SETTLE_INTERVAL_SECONDS zero",
			env:     map[string]string{"SETTLE_INTERVAL_SECONDS": "0"},
			wantErr: "SETTLE_INTERVAL_SECONDS must be > 0",
		},
		{
			name:    "SETTLE_INTERVAL_SECONDS negative",
			env:     map[string]string{"SETTLE_INTERVAL_SECONDS": "-1"},
			wantErr: "SETTLE_INTERVAL_SECONDS must be > 0",
		},
		{
			name:    "ANTI_SNIPE_SECONDS negative",
			env:     map[string]string{"ANTI_SNIPE_SECONDS": "-1"},
			wantErr: "ANTI_SNIPE_SECONDS must be >= 0",
		},
		{
			name:    "WEBHOOK_TIMEOUT_MS zero",
			env:     map[string]string{"WEBHOOK_TIMEOUT_MS": "0"},
			wantErr: "WEBHOOK_TIMEOUT_MS must be > 0",
		},
		{
			name:    "WEBHOOK_TIMEOUT_MS negative",
			env:     map[string]string{"WEBHOOK_TIMEOUT_MS": "-10"},
			wantErr: "WEBHOOK_TIMEOUT_MS must be > 0",
		},
		{
			name:    "PLATFORM_FEE_PCT negative",
			env:     map[string]string{"PLATFORM_FEE_PCT": "-0.01"},
			wantErr: "PLATFORM_FEE_PCT must be in [0, 1)",
		},
		{
			name:    "PLATFORM_FEE_PCT equal to 1",
			env:     map[string]string{"PLATFORM_FEE_PCT": "1.0"},
			wantErr: "PLATFORM_FEE_PCT must be in [0, 1)",
		},
		{
			name:    "PLATFORM_FEE_PCT above 1",
			env:     map[string]string{"PLATFORM_FEE_PCT": "1.5"},
			wantErr: "PLATFORM_FEE_PCT must be in [0, 1)",
		},
		{
			name:    "PLATFORM_FEE_PCT NaN",
			env:     map[string]string{"PLATFORM_FEE_PCT": "NaN"},
			wantErr: "PLATFORM_FEE_PCT must be in [0, 1)",
		},
		{
			name:    "DEFAULT_TAX_ID zero",
			env:     map[string]string{"DEFAULT_TAX_ID": "0"},
			wantErr: "DEFAULT_TAX_ID must be > 0",
		},
		{
			name:    "DEFAULT_METODE_ID zero",
			env:     map[string]string{"DEFAULT_METODE_ID": "0"},
			wantErr: "DEFAULT_METODE_ID must be > 0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			chdirTemp(t, t.TempDir())
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			_, err := Load()
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestLoad_ValidBoundaryValues(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{
			name: "zero anti-snipe and zero platform fee",
			env: map[string]string{
				"ANTI_SNIPE_SECONDS": "0",
				"PLATFORM_FEE_PCT":   "0",
				"HTTP_PORT":          "1",
			},
		},
		{
			name: "max port and standard fee",
			env: map[string]string{
				"HTTP_PORT":        "65535",
				"PLATFORM_FEE_PCT": "0.05",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			chdirTemp(t, t.TempDir())
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if _, err := Load(); err != nil {
				t.Fatalf("Load() unexpected error: %v", err)
			}
		})
	}
}
