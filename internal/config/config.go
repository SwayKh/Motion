package config

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds all environment-driven application configuration.
type Config struct {
	Env               string
	Port              string
	SessionTTL        time.Duration
	SessionIdleTTL    time.Duration
	SecureCookies     bool
	TrustedOrigins    []string
	TrustedProxies    []string
	RateLimitLogin    int
	RateLimitRegister int
	RateLimitReset    int
	RateLimitVerify   int
	RateLimitUpload   int
	SMTPHost          string
	SMTPPort          int
	SMTPUser          string
	SMTPPass          string
	SMTPFrom          string
	SMTPRequireTLS    bool
	BaseURL           string

	// Storage locations (relative to the process working directory unless absolute).
	DataDir    string
	UploadDir  string
	OutputDir  string
	TempDir    string
	PreviewDir string

	// Encryption at rest.
	EncryptionKey string

	// Retention / cleanup.
	Retention       time.Duration
	CleanupInterval time.Duration

	// JobTimeout bounds a single FFmpeg processing job. A hung encoder is
	// killed and the job fails instead of blocking a worker forever.
	JobTimeout time.Duration

	// Upload validation.
	MaxUploadBytes     int64
	MaxDurationSeconds float64
	MaxWidth           int
	MaxHeight          int

	// Quotas.
	MaxActiveUploadsPerUser  int
	MaxSourceFilesPerUser    int
	MaxOutputsPerUser        int
	MaxStoredBytesPerUser    int64
	MaxConcurrentJobsPerUser int
	MaxGlobalConcurrentJobs  int
	MaxTotalStorageBytes     int64
	MinFreeDiskBytes         int64

	// Email verification.
	RequireEmailVerification bool
	EmailVerificationTTL     time.Duration
	DevEmailOutbox           bool
}

// Load reads configuration from the environment, applies defaults and validates.
// A non-empty environment value that cannot be parsed is an error rather than a
// silent fallback, so a typo cannot quietly weaken a limit or security setting.
func Load() (*Config, error) {
	l := &loader{}
	env := l.str("APP_ENV", "development")
	cfg := &Config{
		Env:               env,
		Port:              l.str("PORT", "8080"),
		SessionTTL:        l.duration("SESSION_TTL", 24*time.Hour),
		SessionIdleTTL:    l.duration("SESSION_IDLE_TTL", 2*time.Hour),
		SecureCookies:     l.boolean("SECURE_COOKIES", strings.EqualFold(env, "production")),
		TrustedOrigins:    l.origins("TRUSTED_ORIGINS"),
		TrustedProxies:    split(l.str("TRUSTED_PROXIES", "")),
		RateLimitLogin:    l.integer("RATE_LIMIT_LOGIN", 10),
		RateLimitRegister: l.integer("RATE_LIMIT_REGISTER", 5),
		RateLimitReset:    l.integer("RATE_LIMIT_RESET", 3),
		RateLimitVerify:   l.integer("RATE_LIMIT_VERIFY", 5),
		RateLimitUpload:   l.integer("RATE_LIMIT_UPLOAD", 30),
		SMTPHost:          l.str("SMTP_HOST", ""),
		SMTPPort:          l.integer("SMTP_PORT", 587),
		SMTPUser:          l.raw("SMTP_USER", ""),
		SMTPPass:          l.raw("SMTP_PASS", ""),
		SMTPFrom:          l.str("SMTP_FROM", ""),
		SMTPRequireTLS:    l.boolean("SMTP_REQUIRE_TLS", true),
		BaseURL:           l.str("BASE_URL", "http://localhost:8080"),

		DataDir:       l.str("MOTION_DATA_DIR", "data"),
		UploadDir:     l.str("MOTION_UPLOAD_DIR", "uploads"),
		OutputDir:     l.str("MOTION_OUTPUT_DIR", "outputs"),
		TempDir:       l.str("MOTION_TEMP_DIR", ""),
		PreviewDir:    l.str("MOTION_PREVIEW_DIR", ""),
		EncryptionKey: strings.TrimSpace(l.str("MOTION_ENCRYPTION_KEY", "")),

		Retention:       l.duration("RETENTION", 24*time.Hour),
		CleanupInterval: l.duration("CLEANUP_INTERVAL", time.Hour),
		JobTimeout:      l.duration("JOB_TIMEOUT", 30*time.Minute),

		MaxUploadBytes:     l.int64("MAX_UPLOAD_BYTES", 150<<20),
		MaxDurationSeconds: l.float("MAX_DURATION_SECONDS", 300),
		MaxWidth:           l.integer("MAX_WIDTH", 1920),
		MaxHeight:          l.integer("MAX_HEIGHT", 1080),

		MaxActiveUploadsPerUser:  l.integer("MAX_ACTIVE_UPLOADS_PER_USER", 3),
		MaxSourceFilesPerUser:    l.integer("MAX_SOURCE_FILES_PER_USER", 50),
		MaxOutputsPerUser:        l.integer("MAX_OUTPUTS_PER_USER", 200),
		MaxStoredBytesPerUser:    l.int64("MAX_STORED_BYTES_PER_USER", 5<<30),
		MaxConcurrentJobsPerUser: l.integer("MAX_CONCURRENT_JOBS_PER_USER", 2),
		MaxGlobalConcurrentJobs:  l.integer("MAX_GLOBAL_CONCURRENT_JOBS", 3),
		MaxTotalStorageBytes:     l.int64("MAX_TOTAL_STORAGE_BYTES", 50<<30),
		MinFreeDiskBytes:         l.int64("MIN_FREE_DISK_BYTES", 1<<30),

		RequireEmailVerification: l.boolean("REQUIRE_EMAIL_VERIFICATION", false),
		EmailVerificationTTL:     l.duration("EMAIL_VERIFICATION_TTL", 24*time.Hour),
		DevEmailOutbox:           l.boolean("DEV_EMAIL_OUTBOX", false),
	}

	if cfg.TempDir == "" {
		cfg.TempDir = cfg.DataDir + "/tmp"
	}
	if cfg.PreviewDir == "" {
		cfg.PreviewDir = filepath.Join(cfg.DataDir, "previews")
	}

	if err := cfg.Validate(); err != nil {
		l.addf("%v", err)
	}
	if err := l.err(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// MustLoad is the convenience form used by packages and tests that cannot
// return a configuration error. It panics with the validation message; the main
// binary uses Load so startup failures can be reported without a stack trace.
func MustLoad() *Config {
	cfg, err := Load()
	if err != nil {
		panic(fmt.Sprintf("invalid configuration: %v", err))
	}
	return cfg
}

// Validate rejects clearly invalid configuration.
func (c *Config) Validate() error {
	if err := validatePort(c.Port); err != nil {
		return err
	}
	if c.SessionTTL <= 0 {
		return fmt.Errorf("invalid SESSION_TTL")
	}
	if c.SessionIdleTTL <= 0 {
		return fmt.Errorf("invalid SESSION_IDLE_TTL")
	}
	if c.SessionIdleTTL > c.SessionTTL {
		return fmt.Errorf("SESSION_IDLE_TTL (%s) must not exceed SESSION_TTL (%s)", c.SessionIdleTTL, c.SessionTTL)
	}
	if c.RateLimitLogin < 0 || c.RateLimitRegister < 0 || c.RateLimitReset < 0 || c.RateLimitVerify < 0 || c.RateLimitUpload < 0 {
		return fmt.Errorf("rate limits must be zero (disabled) or positive")
	}
	if c.MaxUploadBytes <= 0 {
		return fmt.Errorf("invalid MAX_UPLOAD_BYTES")
	}
	if math.IsNaN(c.MaxDurationSeconds) || math.IsInf(c.MaxDurationSeconds, 0) || c.MaxDurationSeconds <= 0 {
		return fmt.Errorf("invalid MAX_DURATION_SECONDS")
	}
	if c.MaxWidth <= 0 || c.MaxHeight <= 0 {
		return fmt.Errorf("invalid MAX_WIDTH/MAX_HEIGHT")
	}
	if c.MaxActiveUploadsPerUser < 1 {
		return fmt.Errorf("MAX_ACTIVE_UPLOADS_PER_USER must be at least 1")
	}
	if c.MaxSourceFilesPerUser < 0 || c.MaxOutputsPerUser < 0 {
		return fmt.Errorf("invalid file-count quota")
	}
	if c.MaxStoredBytesPerUser < 0 || c.MaxTotalStorageBytes < 0 || c.MinFreeDiskBytes < 0 {
		return fmt.Errorf("invalid storage quota")
	}
	if c.MaxGlobalConcurrentJobs < 1 {
		return fmt.Errorf("MAX_GLOBAL_CONCURRENT_JOBS must be at least 1")
	}
	if c.MaxConcurrentJobsPerUser < 1 {
		return fmt.Errorf("MAX_CONCURRENT_JOBS_PER_USER must be at least 1")
	}
	if c.Retention <= 0 || c.CleanupInterval <= 0 {
		return fmt.Errorf("invalid retention/cleanup interval")
	}
	if c.JobTimeout <= 0 {
		return fmt.Errorf("invalid JOB_TIMEOUT")
	}
	if c.EmailVerificationTTL <= 0 {
		return fmt.Errorf("invalid EMAIL_VERIFICATION_TTL")
	}
	if c.EncryptionKey != "" && len(c.EncryptionKey) < 16 {
		return fmt.Errorf("MOTION_ENCRYPTION_KEY looks invalid")
	}
	if c.RequireEmailVerification && c.SMTPHost == "" && !c.DevEmailOutbox {
		return fmt.Errorf("REQUIRE_EMAIL_VERIFICATION requires SMTP_HOST or DEV_EMAIL_OUTBOX so verification links can be delivered")
	}
	if strings.EqualFold(c.Env, "production") && c.DevEmailOutbox {
		return fmt.Errorf("DEV_EMAIL_OUTBOX must not be enabled in production because it writes one-time tokens to disk")
	}

	if err := validateStorageLayout(c); err != nil {
		return err
	}
	if err := validateBaseURL(c.BaseURL); err != nil {
		return err
	}
	if c.SMTPHost != "" {
		if strings.ContainsAny(c.SMTPHost, "\r\n") {
			return fmt.Errorf("SMTP_HOST must not contain newlines")
		}
		if c.SMTPPort < 1 || c.SMTPPort > 65535 {
			return fmt.Errorf("SMTP_PORT must be between 1 and 65535")
		}
		if strings.TrimSpace(c.SMTPFrom) == "" {
			return fmt.Errorf("SMTP_FROM is required when SMTP_HOST is configured")
		}
		from, err := mail.ParseAddress(c.SMTPFrom)
		if err != nil || strings.ContainsAny(from.Address, "\r\n") {
			return fmt.Errorf("SMTP_FROM must be a valid email address")
		}
		c.SMTPFrom = from.Address
	}
	for _, entry := range c.TrustedProxies {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, _, err := net.ParseCIDR(entry); err != nil {
				return fmt.Errorf("invalid TRUSTED_PROXIES entry %q: %v", entry, err)
			}
			continue
		}
		if net.ParseIP(entry) == nil {
			return fmt.Errorf("invalid TRUSTED_PROXIES entry %q: expected an IP address or CIDR", entry)
		}
	}
	return nil
}

// EncryptionEnabled reports whether at-rest encryption is configured.
func (c *Config) EncryptionEnabled() bool { return c.EncryptionKey != "" }

func validateStorageLayout(c *Config) error {
	dirs := []struct {
		key  string
		path string
	}{
		{"MOTION_DATA_DIR", c.DataDir},
		{"MOTION_UPLOAD_DIR", c.UploadDir},
		{"MOTION_OUTPUT_DIR", c.OutputDir},
		{"MOTION_TEMP_DIR", c.TempDir},
		{"MOTION_PREVIEW_DIR", c.PreviewDir},
	}
	absolute := make(map[string]string, len(dirs))
	for _, dir := range dirs {
		if strings.TrimSpace(dir.path) == "" {
			return fmt.Errorf("%s must not be empty", dir.key)
		}
		abs, err := filepath.Abs(filepath.Clean(dir.path))
		if err != nil {
			return fmt.Errorf("resolving %s: %v", dir.key, err)
		}
		if abs == string(filepath.Separator) {
			return fmt.Errorf("%s must not be the filesystem root", dir.key)
		}
		absolute[dir.key] = abs
	}
	for i := 0; i < len(dirs); i++ {
		for j := i + 1; j < len(dirs); j++ {
			if absolute[dirs[i].key] == absolute[dirs[j].key] {
				return fmt.Errorf("%s and %s must not point to the same directory", dirs[i].key, dirs[j].key)
			}
		}
	}
	temp := absolute["MOTION_TEMP_DIR"]
	for _, dir := range dirs {
		if dir.key == "MOTION_TEMP_DIR" {
			continue
		}
		other := absolute[dir.key]
		if pathContains(temp, other) {
			return fmt.Errorf("MOTION_TEMP_DIR must not contain %s", dir.key)
		}
		if dir.key != "MOTION_DATA_DIR" && pathContains(other, temp) {
			return fmt.Errorf("MOTION_TEMP_DIR must not be inside %s", dir.key)
		}
	}
	return nil
}

// pathContains reports whether parent is an ancestor of child. Equal paths are
// handled separately by the caller.
func pathContains(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func validatePort(value string) error {
	port := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(value), ":"))
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("PORT must be a number between 1 and 65535 (for example 8080)")
	}
	return nil
}

func validateBaseURL(value string) error {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("BASE_URL must be an absolute URL such as https://motion.example.com")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("BASE_URL must use http or https")
	}
	if u.User != nil {
		return fmt.Errorf("BASE_URL must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("BASE_URL must not contain a query or fragment")
	}
	return nil
}

// loader records every malformed environment value so startup reports all
// configuration problems at once instead of only the first one.
type loader struct {
	errs []string
}

func (l *loader) addf(format string, args ...any) {
	l.errs = append(l.errs, fmt.Sprintf(format, args...))
}

func (l *loader) err() error {
	if len(l.errs) == 0 {
		return nil
	}
	return errors.New(strings.Join(l.errs, "; "))
}

func (l *loader) str(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// raw preserves leading and trailing characters for credentials whose spaces
// may be significant.
func (l *loader) raw(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func (l *loader) integer(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		l.addf("%s must be an integer, got %q", key, v)
		return def
	}
	return i
}

func (l *loader) int64(key string, def int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	i, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		l.addf("%s must be an integer, got %q", key, v)
		return def
	}
	return i
}

func (l *loader) float(key string, def float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		l.addf("%s must be a number, got %q", key, v)
		return def
	}
	return f
}

func (l *loader) boolean(key string, def bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return def
	}
	switch v {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	default:
		l.addf("%s must be true/false (or 1/0), got %q", key, v)
		return def
	}
}

func (l *loader) duration(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		l.addf("%s must be a duration such as 24h or 30m, got %q", key, v)
		return def
	}
	return d
}

func (l *loader) origins(key string) []string {
	raw := split(os.Getenv(key))
	var out []string
	for _, value := range raw {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		u, err := url.Parse(value)
		if err != nil || u.Scheme == "" || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
			l.addf("%s entries must be absolute http(s) origins without credentials", key)
			continue
		}
		host := strings.ToLower(u.Host)
		switch u.Scheme {
		case "https":
			host = strings.TrimSuffix(host, ":443")
		case "http":
			host = strings.TrimSuffix(host, ":80")
		}
		out = append(out, u.Scheme+"://"+host)
	}
	return out
}

func split(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
