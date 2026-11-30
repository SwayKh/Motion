package config

import (
	"strings"
	"testing"
	"time"
)

var configEnvKeys = []string{
	"APP_ENV", "PORT",
	"SESSION_TTL", "SESSION_IDLE_TTL", "SECURE_COOKIES",
	"TRUSTED_ORIGINS", "TRUSTED_PROXIES",
	"RATE_LIMIT_LOGIN", "RATE_LIMIT_REGISTER", "RATE_LIMIT_RESET",
	"RATE_LIMIT_VERIFY", "RATE_LIMIT_UPLOAD",
	"SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASS", "SMTP_FROM",
	"BASE_URL",
	"MOTION_DATA_DIR", "MOTION_UPLOAD_DIR", "MOTION_OUTPUT_DIR",
	"MOTION_TEMP_DIR", "MOTION_PREVIEW_DIR", "MOTION_ENCRYPTION_KEY",
	"RETENTION", "CLEANUP_INTERVAL", "JOB_TIMEOUT",
	"MAX_UPLOAD_BYTES", "MAX_DURATION_SECONDS", "MAX_WIDTH", "MAX_HEIGHT",
	"MAX_ACTIVE_UPLOADS_PER_USER", "MAX_SOURCE_FILES_PER_USER",
	"MAX_OUTPUTS_PER_USER", "MAX_STORED_BYTES_PER_USER",
	"MAX_CONCURRENT_JOBS_PER_USER", "MAX_GLOBAL_CONCURRENT_JOBS",
	"MAX_TOTAL_STORAGE_BYTES", "MIN_FREE_DISK_BYTES",
	"REQUIRE_EMAIL_VERIFICATION", "EMAIL_VERIFICATION_TTL", "DEV_EMAIL_OUTBOX",
}

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range configEnvKeys {
		t.Setenv(key, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	clearConfigEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if cfg.Env != "development" || cfg.Port != "8080" {
		t.Fatalf("environment/port = %q/%q", cfg.Env, cfg.Port)
	}
	if cfg.SecureCookies {
		t.Fatal("secure cookies enabled by default outside production")
	}
	if cfg.SessionTTL != 24*time.Hour || cfg.SessionIdleTTL != 2*time.Hour {
		t.Fatalf("session TTLs = %s/%s", cfg.SessionTTL, cfg.SessionIdleTTL)
	}
	if cfg.MaxUploadBytes != 150<<20 || cfg.MaxDurationSeconds != 300 {
		t.Fatalf("upload limits = %d/%v", cfg.MaxUploadBytes, cfg.MaxDurationSeconds)
	}
	if cfg.TempDir != "data/tmp" || cfg.PreviewDir != "data/previews" {
		t.Fatalf("derived directories = %q/%q", cfg.TempDir, cfg.PreviewDir)
	}
}

func TestLoadProductionDefaultsSecureCookies(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("APP_ENV", "production")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load production: %v", err)
	}
	if !cfg.SecureCookies {
		t.Fatal("secure cookies are not enabled by default in production")
	}
}

func TestLoadRejectsMalformedEnvironment(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		want  string
	}{
		{name: "integer", key: "MAX_UPLOAD_BYTES", value: "not-a-number", want: "MAX_UPLOAD_BYTES"},
		{name: "duration", key: "JOB_TIMEOUT", value: "30 minutes", want: "JOB_TIMEOUT"},
		{name: "boolean", key: "REQUIRE_EMAIL_VERIFICATION", value: "sometimes", want: "REQUIRE_EMAIL_VERIFICATION"},
		{name: "nan duration limit", key: "MAX_DURATION_SECONDS", value: "NaN", want: "MAX_DURATION_SECONDS"},
		{name: "trusted proxy", key: "TRUSTED_PROXIES", value: "not-an-ip", want: "TRUSTED_PROXIES"},
		{name: "trusted origin", key: "TRUSTED_ORIGINS", value: "example.com", want: "TRUSTED_ORIGINS"},
		{name: "base url", key: "BASE_URL", value: "not-a-url", want: "BASE_URL"},
		{name: "base url credentials", key: "BASE_URL", value: "https://user:pass@example.com", want: "credentials"},
		{name: "origin credentials", key: "TRUSTED_ORIGINS", value: "https://user:pass@example.com", want: "TRUSTED_ORIGINS"},
		{name: "idle exceeds absolute", key: "SESSION_IDLE_TTL", value: "25h", want: "SESSION_IDLE_TTL"},
		{name: "zero global workers", key: "MAX_GLOBAL_CONCURRENT_JOBS", value: "0", want: "MAX_GLOBAL_CONCURRENT_JOBS"},
		{name: "negative rate limit", key: "RATE_LIMIT_LOGIN", value: "-1", want: "rate limits"},
		{name: "invalid port", key: "PORT", value: "not-a-port", want: "PORT"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			if err == nil {
				t.Fatalf("%s=%q was accepted", tc.key, tc.value)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadRejectsUnsafeProductionEmailOutbox(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("APP_ENV", "production")
	t.Setenv("DEV_EMAIL_OUTBOX", "true")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "DEV_EMAIL_OUTBOX") {
		t.Fatalf("production dev outbox error = %v", err)
	}
}

func TestLoadRequiresSMTPFromWhenSMTPConfigured(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("SMTP_HOST", "smtp.example.com")
	_, err := Load()
	if err == nil || !strings.Contains(err.Error(), "SMTP_FROM") {
		t.Fatalf("missing SMTP_FROM error = %v", err)
	}
}

func TestLoadNormalizesTrustedValues(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("TRUSTED_ORIGINS", "https://motion.example.com/some/path,http://localhost:8080")
	t.Setenv("TRUSTED_PROXIES", "10.0.0.0/8, 192.0.2.1")
	t.Setenv("BASE_URL", "https://motion.example.com")
	t.Setenv("MAX_UPLOAD_BYTES", "1234")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.TrustedOrigins) != 2 || cfg.TrustedOrigins[0] != "https://motion.example.com" {
		t.Fatalf("trusted origins = %#v", cfg.TrustedOrigins)
	}
	if len(cfg.TrustedProxies) != 2 {
		t.Fatalf("trusted proxies = %#v", cfg.TrustedProxies)
	}
	if cfg.MaxUploadBytes != 1234 {
		t.Fatalf("max upload bytes = %d", cfg.MaxUploadBytes)
	}
}

func TestLoadReportsMultipleProblems(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("MAX_UPLOAD_BYTES", "bad")
	t.Setenv("JOB_TIMEOUT", "bad")
	_, err := Load()
	if err == nil {
		t.Fatal("invalid environment was accepted")
	}
	if !strings.Contains(err.Error(), "MAX_UPLOAD_BYTES") || !strings.Contains(err.Error(), "JOB_TIMEOUT") {
		t.Fatalf("error did not report both problems: %v", err)
	}
}

func TestLoadSMTPRequireTLSDefaultAndOptOut(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("SMTP_HOST", "smtp.example.com")
	t.Setenv("SMTP_FROM", "motion@example.com")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load SMTP config: %v", err)
	}
	if !cfg.SMTPRequireTLS {
		t.Fatal("SMTP_REQUIRE_TLS did not default to true")
	}

	t.Setenv("SMTP_REQUIRE_TLS", "false")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load SMTP opt-out: %v", err)
	}
	if cfg.SMTPRequireTLS {
		t.Fatal("SMTP_REQUIRE_TLS=false was ignored")
	}
}

func TestLoadRejectsUnsafeStorageLayout(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
		want  string
	}{
		{"temp equals data", "MOTION_TEMP_DIR", "data", "MOTION_TEMP_DIR"},
		{"data is root", "MOTION_DATA_DIR", "/", "MOTION_DATA_DIR"},
		{"temp is root", "MOTION_TEMP_DIR", ".", "MOTION_TEMP_DIR"},
		{"upload equals data", "MOTION_UPLOAD_DIR", "data", "MOTION_UPLOAD_DIR"},
		{"output equals data", "MOTION_OUTPUT_DIR", "data", "MOTION_OUTPUT_DIR"},
		{"temp inside uploads", "MOTION_TEMP_DIR", "uploads/tmp", "MOTION_TEMP_DIR"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv(tc.key, tc.value)
			_, err := Load()
			if err == nil {
				t.Fatalf("%s=%q was accepted", tc.key, tc.value)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadNormalizesSMTPFrom(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("SMTP_HOST", "smtp.example.com")
	t.Setenv("SMTP_FROM", "Motion <motion@example.com>")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load SMTP from: %v", err)
	}
	if cfg.SMTPFrom != "motion@example.com" {
		t.Fatalf("SMTP_FROM = %q, want bare address", cfg.SMTPFrom)
	}
}
