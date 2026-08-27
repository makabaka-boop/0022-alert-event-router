// Package config loads runtime configuration from environment variables with defaults.
package config

import "os"

// Config holds the service runtime configuration.
type Config struct {
	Addr      string
	DBPath    string
	ClockSkew int64
	// Retry.
	RetryMaxAttempts int
	RetryBaseDelay   int
	RetryMaxDelay    int
}

// Load reads configuration from the environment, applying defaults.
func Load() Config {
	return Config{
		Addr:             getenv("ADDR", ":8080"),
		DBPath:           getenv("DB_PATH", "data/alert.db"),
		ClockSkew:        getenvInt64("CLOCK_SKEW_SECONDS", 300),
		RetryMaxAttempts: int(getenvInt64("RETRY_MAX_ATTEMPTS", 5)),
		RetryBaseDelay:   int(getenvInt64("RETRY_BASE_DELAY_SECONDS", 2)),
		RetryMaxDelay:    int(getenvInt64("RETRY_MAX_DELAY_SECONDS", 120)),
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func getenvInt64(key string, def int64) int64 {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	var out int64
	for _, c := range v {
		if c < '0' || c > '9' {
			return def
		}
		out = out*10 + int64(c-'0')
	}
	return out
}
