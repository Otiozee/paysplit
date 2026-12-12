package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the fully-resolved runtime configuration. Every value comes from the
// environment so the same binary runs locally, in CI and in production.
type Config struct {
	Env      string
	Port     string
	BaseURL  string
	DataDir  string
	DBPath   string
	LogLevel string

	// Security
	EncryptionKey []byte
	TokenPepper   string
	SessionTTL    time.Duration
	VerifyTTL     time.Duration
	ResetTTL      time.Duration
	ResetBaseURL  string
	CORSOrigins   []string
	RateLimitIP   int
	RateLimitAuth int

	// Payments (HePaid) and the local sandbox fallback.
	PaymentProvider      string
	Currency             string
	HePaidBaseURL        string
	HePaidSecretKey      string
	HePaidWebhookSecret  string
	HePaidCallbackURL    string
	PaymentSimulatorAuto bool

	// KYC.
	KYCProvider      string
	DojahAppID       string
	DojahAPIKey      string
	DojahBaseURL     string
	KYCSandboxAuto   bool
	KYCWebhookSecret string

	// Email.
	EmailProvider string
	SMTPHost      string
	SMTPPort      int
	SMTPUsername  string
	SMTPPassword  string
	EmailFrom     string
	EmailFromName string

	// Scheduler / bootstrap.
	SchedulerEnabled bool
	SchedulerTick    time.Duration
	AdminEmail       string
	AdminPassword    string
	AdminFirstName   string
	AdminLastName    string
	AdminPhone       string
}

// Load reads the environment and applies safe defaults. It returns an error only
// for genuinely unusable configuration; missing optional providers fall back to
// local sandboxes so the project runs out of the box.
func Load() (*Config, error) {
	loadDotEnv(".env")
	c := &Config{
		Env:      env("APP_ENV", "development"),
		Port:     env("PORT", "8080"),
		BaseURL:  strings.TrimRight(env("BASE_URL", env("RENDER_EXTERNAL_URL", "http://localhost:8080")), "/"),
		DataDir:  env("DATA_DIR", "./data"),
		DBPath:   env("DATABASE_PATH", "./data/paysplit.db"),
		LogLevel: env("LOG_LEVEL", "info"),

		TokenPepper:   env("TOKEN_PEPPER", "change-me-token-pepper"),
		SessionTTL:    envDuration("SESSION_TTL", 30*24*time.Hour),
		VerifyTTL:     envDuration("VERIFY_TTL", 24*time.Hour),
		ResetTTL:      envDuration("RESET_TTL", 60*time.Minute),
		ResetBaseURL:  env("RESET_BASE_URL", "http://localhost:3000/reset-password"),
		CORSOrigins:   splitCSV(env("CORS_ORIGINS", "*")),
		RateLimitIP:   envInt("RATE_LIMIT_IP_PER_MIN", 300),
		RateLimitAuth: envInt("RATE_LIMIT_AUTH_PER_MIN", 20),

		PaymentProvider:      strings.ToLower(env("PAYMENT_PROVIDER", "sandbox")),
		Currency:             strings.ToUpper(env("PAYMENT_CURRENCY", "NGN")),
		HePaidBaseURL:        strings.TrimRight(env("HEPAID_BASE_URL", "https://hepaid-be-dev-14573850302.europe-west1.run.app/v1"), "/"),
		HePaidSecretKey:      env("HEPAID_SECRET_KEY", ""),
		HePaidWebhookSecret:  env("HEPAID_WEBHOOK_SECRET", ""),
		HePaidCallbackURL:    env("HEPAID_CALLBACK_URL", "http://localhost:8080/v1/webhooks/hepaid/return"),
		PaymentSimulatorAuto: envBool("PAYMENT_SIMULATOR_AUTOCONFIRM", true),

		KYCProvider:      strings.ToLower(env("KYC_PROVIDER", "sandbox")),
		DojahAppID:       env("DOJAH_APP_ID", ""),
		DojahAPIKey:      env("DOJAH_API_KEY", ""),
		DojahBaseURL:     strings.TrimRight(env("DOJAH_BASE_URL", "https://sandbox.dojah.io"), "/"),
		KYCSandboxAuto:   envBool("KYC_SANDBOX_AUTO", false),
		KYCWebhookSecret: env("KYC_WEBHOOK_SECRET", ""),

		EmailProvider: env("EMAIL_PROVIDER", "log"),
		SMTPHost:      env("SMTP_HOST", ""),
		SMTPPort:      envInt("SMTP_PORT", 587),
		SMTPUsername:  env("SMTP_USERNAME", ""),
		SMTPPassword:  env("SMTP_PASSWORD", ""),
		EmailFrom:     env("EMAIL_FROM", "no-reply@talentnation.ai"),
		EmailFromName: env("EMAIL_FROM_NAME", "PaySplit"),

		SchedulerEnabled: envBool("SCHEDULER_ENABLED", true),
		SchedulerTick:    envDuration("SCHEDULER_TICK", 30*time.Second),
		AdminEmail:       strings.ToLower(strings.TrimSpace(env("ADMIN_EMAIL", ""))),
		AdminPassword:    env("ADMIN_PASSWORD", ""),
		AdminFirstName:   env("ADMIN_FIRST_NAME", "PaySplit"),
		AdminLastName:    env("ADMIN_LAST_NAME", "Admin"),
		AdminPhone:       env("ADMIN_PHONE", "+2340000000000"),
	}

	c.EncryptionKey = encryptionKey(env("APP_ENCRYPTION_KEY", ""))

	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) validate() error {
	if c.Port == "" {
		return errors.New("PORT must not be empty")
	}
	if c.PaymentProvider == "hepaid" && c.HePaidSecretKey == "" {
		return errors.New("HEPAID_SECRET_KEY is required when PAYMENT_PROVIDER=hepaid")
	}
	if c.PaymentProvider == "hepaid" && c.HePaidWebhookSecret == "" {
		return errors.New("HEPAID_WEBHOOK_SECRET is required when PAYMENT_PROVIDER=hepaid")
	}
	if c.KYCProvider == "dojah" && (c.DojahAppID == "" || c.DojahAPIKey == "") {
		return errors.New("DOJAH_APP_ID and DOJAH_API_KEY are required when KYC_PROVIDER=dojah")
	}
	switch c.EmailProvider {
	case "log", "smtp":
	default:
		return fmt.Errorf("EMAIL_PROVIDER must be log or smtp, got %q", c.EmailProvider)
	}
	switch c.PaymentProvider {
	case "sandbox", "hepaid":
	default:
		return fmt.Errorf("PAYMENT_PROVIDER must be sandbox or hepaid, got %q", c.PaymentProvider)
	}
	switch c.KYCProvider {
	case "sandbox", "dojah":
	default:
		return fmt.Errorf("KYC_PROVIDER must be sandbox or dojah, got %q", c.KYCProvider)
	}
	return nil
}

// IsProduction reports whether the process is running with production semantics.
func (c *Config) IsProduction() bool { return c.Env == "production" }

func encryptionKey(raw string) []byte {
	raw = strings.TrimSpace(raw)
	if raw != "" {
		// A hex/base64-agnostic approach: hash whatever secret material was given
		// to exactly 32 bytes for AES-256.
		sum := sha256.Sum256([]byte(raw))
		return sum[:]
	}
	sum := sha256.Sum256([]byte("paysplit-development-only-encryption-key"))
	return sum[:]
}

// loadDotEnv applies a local .env file without overriding variables that are
// already set in the process environment. It intentionally supports only the
// common KEY=VALUE subset (comments, optional export and quoted values).
func loadDotEnv(path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
				if unquoted, err := strconv.Unquote(value); err == nil {
					value = unquoted
				} else {
					value = value[1 : len(value)-1]
				}
			}
		}
		_ = os.Setenv(key, value)
	}
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	if v, ok := os.LookupEnv(key); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok {
		if d, err := time.ParseDuration(strings.TrimSpace(v)); err == nil {
			return d
		}
	}
	return def
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
