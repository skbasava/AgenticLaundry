package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all configuration loaded from environment variables.
type Config struct {
	ServiceName string
	Env         string

	HTTPPort    int
	GRPCPort    int
	MetricsPort int

	DB       DBConfig
	Redpanda RedpandaConfig
	Redis    RedisConfig
	Firebase FirebaseConfig

	Razorpay  RazorpayConfig
	BillDesk  BillDeskConfig
	Telegram  TelegramConfig
	WhatsApp  WhatsAppConfig
	GCalendar GoogleCalendarConfig
}

type DBConfig struct {
	Host         string
	Port         int
	User         string
	Password     string
	Name         string
	SSLMode      string
	MaxOpenConns int
	MaxIdleConns int
	ConnTimeout  time.Duration
}

func (d DBConfig) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s connect_timeout=%d",
		d.Host, d.Port, d.User, d.Password, d.Name, d.SSLMode,
		int(d.ConnTimeout.Seconds()),
	)
}

type RedpandaConfig struct {
	Brokers        []string
	SchemaRegistry string
	SASL           bool
	SASLUser       string
	SASLPassword   string
	TLS            bool
}

type RedisConfig struct {
	Addr     string
	Password string
	DB       int
}

type FirebaseConfig struct {
	ProjectID       string
	CredentialsFile string
}

type RazorpayConfig struct {
	KeyID         string
	KeySecret     string
	WebhookSecret string
}

type BillDeskConfig struct {
	MerchantID string
	ClientID   string
	SecretKey  string
	BaseURL    string
}

type TelegramConfig struct {
	BotToken    string
	WebhookURL  string
	StaffChatID string
}

type WhatsAppConfig struct {
	PhoneNumberID      string
	AccessToken        string
	AppSecret          string
	WebhookVerifyToken string
	BusinessAccountID  string
	OwnershipModel     string
}

type GoogleCalendarConfig struct {
	CredentialsFile string
	TokenFile       string
}

// Load reads configuration from environment variables.
// Supports the Docker/K8s _FILE suffix convention: if FOO_FILE is set,
// its value is treated as a file path and the file contents become FOO.
// Only DB_PASSWORD and FIREBASE_PROJECT_ID are required; everything else
// has a sensible default so services can start in local dev with minimal config.
func Load(serviceName string) (*Config, error) {
	brokerStr := getEnv("REDPANDA_BROKERS", getEnv("REDPANDA_BROKER", "localhost:9092"))
	brokers := strings.Split(brokerStr, ",")

	c := &Config{
		ServiceName: serviceName,
		Env:         getEnv("ENV", "local"),
		HTTPPort:    getEnvInt("HTTP_PORT", 8080),
		GRPCPort:    getEnvInt("GRPC_PORT", 9090),
		MetricsPort: getEnvInt("METRICS_PORT", 9091),

		DB: DBConfig{
			Host:         getEnv("DB_HOST", "localhost"),
			Port:         getEnvInt("DB_PORT", 5432),
			User:         getEnv("DB_USER", "laundry_app"),
			Password:     requireEnv("DB_PASSWORD"),
			Name:         getEnv("DB_NAME", "laundryos"),
			SSLMode:      getEnv("DB_SSLMODE", "disable"),
			MaxOpenConns: getEnvInt("DB_MAX_OPEN_CONNS", 25),
			MaxIdleConns: getEnvInt("DB_MAX_IDLE_CONNS", 5),
			ConnTimeout:  time.Duration(getEnvInt("DB_CONN_TIMEOUT_SEC", 5)) * time.Second,
		},

		Redpanda: RedpandaConfig{
			Brokers:        brokers,
			SchemaRegistry: getEnv("REDPANDA_SCHEMA_REGISTRY", "http://localhost:8081"),
			SASL:           getEnvBool("REDPANDA_SASL", false),
			SASLUser:       getEnv("REDPANDA_SASL_USER", ""),
			SASLPassword:   getEnv("REDPANDA_SASL_PASSWORD", ""),
			TLS:            getEnvBool("REDPANDA_TLS", false),
		},

		Redis: RedisConfig{
			Addr:     getEnv("REDIS_ADDR", "localhost:6379"),
			Password: getEnv("REDIS_PASSWORD", ""),
			DB:       getEnvInt("REDIS_DB", 0),
		},

		Firebase: FirebaseConfig{
			ProjectID:       getEnv("FIREBASE_PROJECT_ID", ""),
			CredentialsFile: getEnv("FIREBASE_CREDENTIALS_FILE", "/secrets/firebase-sa.json"),
		},

		Razorpay: RazorpayConfig{
			KeyID:         getEnv("RAZORPAY_KEY_ID", ""),
			KeySecret:     requireEnv("RAZORPAY_KEY_SECRET"),
			WebhookSecret: getEnv("RAZORPAY_WEBHOOK_SECRET", ""),
		},

		BillDesk: BillDeskConfig{
			MerchantID: getEnv("BILLDESK_MERCHANT_ID", ""),
			ClientID:   getEnv("BILLDESK_CLIENT_ID", ""),
			SecretKey:  getEnv("BILLDESK_SECRET_KEY", ""),
			BaseURL:    getEnv("BILLDESK_BASE_URL", "https://api.billdesk.com"),
		},

		Telegram: TelegramConfig{
			BotToken:    getEnv("TELEGRAM_BOT_TOKEN", ""),
			WebhookURL:  getEnv("TELEGRAM_WEBHOOK_URL", ""),
			StaffChatID: getEnv("TELEGRAM_STAFF_CHAT_ID", ""),
		},

		WhatsApp: WhatsAppConfig{
			PhoneNumberID:      getEnv("WHATSAPP_PHONE_NUMBER_ID", ""),
			AccessToken:        getEnv("WHATSAPP_ACCESS_TOKEN", ""),
			AppSecret:          getEnv("WHATSAPP_APP_SECRET", ""),
			WebhookVerifyToken: getEnv("WHATSAPP_WEBHOOK_VERIFY_TOKEN", ""),
			BusinessAccountID:  getEnv("WHATSAPP_BUSINESS_ACCOUNT_ID", ""),
			OwnershipModel:     getEnv("WHATSAPP_OWNERSHIP_MODEL", "shared"),
		},

		GCalendar: GoogleCalendarConfig{
			CredentialsFile: getEnv("GCAL_CREDENTIALS_FILE", "/secrets/gcal-sa.json"),
			TokenFile:       getEnv("GCAL_TOKEN_FILE", "/secrets/gcal-token.json"),
		},
	}

	return c, nil
}

// ─── Helpers ──────────────────────────────────────────────────────────────────

// requireEnv reads a value supporting the _FILE suffix.
// FOO_FILE=/run/secrets/foo  →  reads file contents as the value for FOO
// FOO=bar                    →  uses bar directly
// Neither set               →  returns "" (no panic — services decide what's required)
func requireEnv(key string) string {
	// Check _FILE variant first (Docker secrets / K8s secret mounts)
	if filePath := os.Getenv(key + "_FILE"); filePath != "" {
		data, err := os.ReadFile(filePath)
		if err != nil {
			// File specified but unreadable — surface clearly
			panic(fmt.Sprintf("env %s_FILE=%s: cannot read file: %v", key, filePath, err))
		}
		return strings.TrimSpace(string(data))
	}
	// Direct env var
	return os.Getenv(key)
}

func getEnv(key, defaultVal string) string {
	// Support _FILE suffix for any env var
	if filePath := os.Getenv(key + "_FILE"); filePath != "" {
		data, err := os.ReadFile(filePath)
		if err == nil {
			return strings.TrimSpace(string(data))
		}
	}
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

func getEnvInt(key string, defaultVal int) int {
	if v := getEnv(key, ""); v != "" {
		i, err := strconv.Atoi(v)
		if err == nil {
			return i
		}
	}
	return defaultVal
}

func getEnvBool(key string, defaultVal bool) bool {
	if v := getEnv(key, ""); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			return b
		}
	}
	return defaultVal
}
