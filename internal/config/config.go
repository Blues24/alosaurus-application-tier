package config

import (
	"fmt"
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

	cfg := Config{
		DSN:                getenv("DB_DSN", "root:root@tcp(127.0.0.1:3306)/alosaurus?parseTime=true&timeout=5s"),
		HTTPPort:           getenvInt("HTTP_PORT", 8081),
		WSInternalURL:      getenv("WS_INTERNAL_URL", "http://127.0.0.1:8080"),
		InternalSecret:     getenv("INTERNAL_SECRET", "dev-secret"),
		WebhookTimeoutMS:   getenvInt("WEBHOOK_TIMEOUT_MS", 2000),
		AntiSnipeSeconds:   getenvInt("ANTI_SNIPE_SECONDS", 30),
		SettleIntervalSecs: getenvInt("SETTLE_INTERVAL_SECONDS", 5),
		PlatformFeePct:     getenvFloat("PLATFORM_FEE_PCT", 0.05),
		DefaultTaxID:       getenvInt("DEFAULT_TAX_ID", 3),
		DefaultMetodeID:    getenvInt("DEFAULT_METODE_ID", 1),
	}
	if cfg.DSN == "" {
		return cfg, fmt.Errorf("DB_DSN is required")
	}
	if cfg.HTTPPort <= 0 || cfg.HTTPPort > 65535 {
		return cfg, fmt.Errorf("HTTP_PORT must be 1..65535, got %d", cfg.HTTPPort)
	}
	return cfg, nil
}

func getenv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getenvInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func getenvFloat(key string, def float64) float64 {
	if v, ok := os.LookupEnv(key); ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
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
