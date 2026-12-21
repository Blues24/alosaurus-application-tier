package config

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
)

// Config holds all runtime settings, sourced from environment variables.
// Optional .env support: a plain KEY=VALUE .env file next to the binary or
// in the working directory is loaded first (no third-party dep needed).
type Config struct {
	// DB
	DSN string

	// HTTP
	HTTPPort int

	// Realtime bridge
	WSInternalURL    string // base URL of alosaurus-realtime-ws
	InternalSecret   string // shared secret, sent as X-Internal-Secret
	WebhookTimeoutMS int

	// Auction rules
	AntiSnipeSeconds   int
	SettleIntervalSecs int
	// Default settlement parameters
	PlatformFeePct  float64 // commission taken from harga_terbentuk (0.05 = 5%)
	DefaultTaxID    int     // jenis_pajak.id used at settlement
	DefaultMetodeID int     // metode_pembayaran.id used at settlement
}

func Load() (Config, error) {
	loadDotEnv(".env")

	var err error
	cfg := Config{
		DSN:            getenv("DB_DSN", "root:root@tcp(127.0.0.1:3306)/alosaurus?parseTime=true&timeout=5s"),
		WSInternalURL:  getenv("WS_INTERNAL_URL", "http://127.0.0.1:8080"),
		InternalSecret: getenv("INTERNAL_SECRET", "dev-secret"),
	}
	if cfg.HTTPPort, err = getenvInt("HTTP_PORT", 8081); err != nil {
		return cfg, err
	}
	if cfg.WebhookTimeoutMS, err = getenvInt("WEBHOOK_TIMEOUT_MS", 2000); err != nil {
		return cfg, err
	}
	if cfg.AntiSnipeSeconds, err = getenvInt("ANTI_SNIPE_SECONDS", 30); err != nil {
		return cfg, err
	}
	if cfg.SettleIntervalSecs, err = getenvInt("SETTLE_INTERVAL_SECONDS", 5); err != nil {
		return cfg, err
	}
	if cfg.PlatformFeePct, err = getenvFloat("PLATFORM_FEE_PCT", 0.05); err != nil {
		return cfg, err
	}
	if cfg.DefaultTaxID, err = getenvInt("DEFAULT_TAX_ID", 3); err != nil {
		return cfg, err
	}
	if cfg.DefaultMetodeID, err = getenvInt("DEFAULT_METODE_ID", 1); err != nil {
		return cfg, err
	}

	if cfg.DSN == "" {
		return cfg, fmt.Errorf("DB_DSN is required")
	}
	if cfg.HTTPPort <= 0 || cfg.HTTPPort > 65535 {
		return cfg, fmt.Errorf("HTTP_PORT must be 1..65535, got %d", cfg.HTTPPort)
	}
	if cfg.SettleIntervalSecs <= 0 {
		return cfg, fmt.Errorf("SETTLE_INTERVAL_SECONDS must be > 0, got %d", cfg.SettleIntervalSecs)
	}
	if cfg.AntiSnipeSeconds < 0 {
		return cfg, fmt.Errorf("ANTI_SNIPE_SECONDS must be >= 0, got %d", cfg.AntiSnipeSeconds)
	}
	if cfg.WebhookTimeoutMS <= 0 {
		return cfg, fmt.Errorf("WEBHOOK_TIMEOUT_MS must be > 0, got %d", cfg.WebhookTimeoutMS)
	}
	if math.IsNaN(cfg.PlatformFeePct) || cfg.PlatformFeePct < 0 || cfg.PlatformFeePct >= 1 {
		return cfg, fmt.Errorf("PLATFORM_FEE_PCT must be in [0, 1), got %v", cfg.PlatformFeePct)
	}
	if cfg.DefaultTaxID <= 0 {
		return cfg, fmt.Errorf("DEFAULT_TAX_ID must be > 0, got %d", cfg.DefaultTaxID)
	}
	if cfg.DefaultMetodeID <= 0 {
		return cfg, fmt.Errorf("DEFAULT_METODE_ID must be > 0, got %d", cfg.DefaultMetodeID)
	}
	return cfg, nil
}

func getenv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func getenvInt(key string, def int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: invalid integer %q: %w", key, v, err)
	}
	return n, nil
}

func getenvFloat(key string, def float64) (float64, error) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("%s: invalid float %q: %w", key, v, err)
	}
	return f, nil
}

// loadDotEnv is a minimal KEY=VALUE loader: skips comments/blank lines,
// never overrides existing env vars.
func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.Index(line, "=")
		if i <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:i])
		val := strings.TrimSpace(line[i+1:])
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
}
