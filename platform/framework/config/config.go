package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/yzxingtu2026/ainp/platform/framework/credential"
)

type Config struct {
	SandboxRunner           SandboxRunnerConfig `yaml:"sandbox_runner"`
	Server                  ServerConfig        `yaml:"server"`
	Database                DatabaseConfig      `yaml:"database"`
	Logging                 LoggingConfig       `yaml:"logging"`
	Auth                    AuthConfig          `yaml:"auth"`
	MCP                     MCPConfig           `yaml:"mcp"`
	I18n                    I18nConfig          `yaml:"i18n"`
	Storage                 StorageConfig       `yaml:"storage"`
	Outbox                  OutboxConfig        `yaml:"outbox"`
	Redis                   RedisConfig         `yaml:"redis"`
	Jobs                    JobsConfig          `yaml:"jobs"`
	AI                      AIConfig            `yaml:"ai"`
	CredentialEncryptionKey string              `yaml:"credential_encryption_key"`
	StateFile               string              `yaml:"state_file"` // 安装状态文件路径，默认 configs/state.yaml
}

type SandboxRunnerConfig struct {
	HeartbeatTTL       time.Duration `yaml:"heartbeat_ttl"`
	PollTimeout        time.Duration `yaml:"poll_timeout"`
	JobTimeout         time.Duration `yaml:"job_timeout"`
	LeaseTTL           time.Duration `yaml:"lease_ttl"`
	ExecDefaultTimeout time.Duration `yaml:"exec_default_timeout"`
	ExecMaxTimeout     time.Duration `yaml:"exec_max_timeout"`
}

func (c SandboxRunnerConfig) ExecDefaultDuration() time.Duration {
	if c.ExecDefaultTimeout > 0 {
		return c.ExecDefaultTimeout
	}
	return time.Minute
}

func (c SandboxRunnerConfig) ExecMaxDuration() time.Duration {
	if c.ExecMaxTimeout > 0 {
		return c.ExecMaxTimeout
	}
	return 10 * time.Minute
}

func (c SandboxRunnerConfig) TTL() time.Duration {
	if c.HeartbeatTTL > 0 {
		return c.HeartbeatTTL
	}
	return 90 * time.Second
}

func (c SandboxRunnerConfig) PollDuration() time.Duration {
	if c.PollTimeout > 0 {
		return c.PollTimeout
	}
	return 20 * time.Second
}
func (c SandboxRunnerConfig) JobDuration() time.Duration {
	if c.JobTimeout > 0 {
		return c.JobTimeout
	}
	return 10 * time.Minute
}
func (c SandboxRunnerConfig) LeaseDuration() time.Duration {
	if c.LeaseTTL > 0 {
		return c.LeaseTTL
	}
	return 30 * time.Second
}

type MCPConfig struct {
	BaseURL    string `yaml:"base_url"`
	WebBaseURL string `yaml:"web_base_url"`
}

type AIConfig struct {
	CredentialEncryptionKey string `yaml:"credential_encryption_key"`
}

// RedisConfig is deployment secret/config for Asynq (not tenant settings).
type RedisConfig struct {
	Addr         string `yaml:"addr"`
	Username     string `yaml:"username"`
	Password     string `yaml:"password"`
	DB           int    `yaml:"db"`
	PoolSize     int    `yaml:"pool_size"`
	DialTimeout  string `yaml:"dial_timeout"`
	ReadTimeout  string `yaml:"read_timeout"`
	WriteTimeout string `yaml:"write_timeout"`
}

func (c RedisConfig) DialTimeoutDuration() time.Duration {
	return parseDurationOr(c.DialTimeout, 5*time.Second)
}
func (c RedisConfig) ReadTimeoutDuration() time.Duration {
	return parseDurationOr(c.ReadTimeout, 3*time.Second)
}
func (c RedisConfig) WriteTimeoutDuration() time.Duration {
	return parseDurationOr(c.WriteTimeout, 3*time.Second)
}

// JobsConfig controls background job workers / enqueue (Issue #21).
type JobsConfig struct {
	// Enabled defaults to false when omitted (HTTP can run without Redis).
	Enabled          *bool          `yaml:"enabled"`
	Concurrency      int            `yaml:"concurrency"`
	Queues           map[string]int `yaml:"queues"`
	DefaultTimeout   string         `yaml:"default_timeout"`
	MaxPayloadBytes  int            `yaml:"max_payload_bytes"`
	ShutdownTimeout  string         `yaml:"shutdown_timeout"`
	RecoveryInterval string         `yaml:"recovery_interval"`
	EmbeddedWorker   bool           `yaml:"embedded_worker"` // dev-only: run worker inside HTTP process
}

func (c JobsConfig) IsEnabled() bool {
	if c.Enabled == nil {
		return false
	}
	return *c.Enabled
}

func (c JobsConfig) DefaultTimeoutDuration() time.Duration {
	return parseDurationOr(c.DefaultTimeout, 5*time.Minute)
}
func (c JobsConfig) ShutdownTimeoutDuration() time.Duration {
	return parseDurationOr(c.ShutdownTimeout, 30*time.Second)
}
func (c JobsConfig) RecoveryIntervalDuration() time.Duration {
	return parseDurationOr(c.RecoveryInterval, 30*time.Second)
}

// OutboxConfig controls Transactional Outbox dispatcher (Issue #20).
type OutboxConfig struct {
	// Enabled defaults to true when omitted; set false to disable the dispatcher.
	Enabled         *bool  `yaml:"enabled"`
	Transport       string `yaml:"transport"` // postgres（默认）；redis 后续
	BatchSize       int    `yaml:"batch_size"`
	PollInterval    string `yaml:"poll_interval"`
	LockTimeout     string `yaml:"lock_timeout"`
	MaxAttempts     int    `yaml:"max_attempts"`
	BackoffBase     string `yaml:"backoff_base"`
	BackoffMax      string `yaml:"backoff_max"`
	ShutdownTimeout string `yaml:"shutdown_timeout"`
}

func (c OutboxConfig) IsEnabled() bool {
	if c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

func (c OutboxConfig) PollIntervalDuration() time.Duration {
	return parseDurationOr(c.PollInterval, time.Second)
}
func (c OutboxConfig) LockTimeoutDuration() time.Duration {
	return parseDurationOr(c.LockTimeout, 30*time.Second)
}
func (c OutboxConfig) BackoffBaseDuration() time.Duration {
	return parseDurationOr(c.BackoffBase, time.Second)
}
func (c OutboxConfig) BackoffMaxDuration() time.Duration {
	return parseDurationOr(c.BackoffMax, 5*time.Minute)
}
func (c OutboxConfig) ShutdownTimeoutDuration() time.Duration {
	return parseDurationOr(c.ShutdownTimeout, 15*time.Second)
}

func parseDurationOr(raw string, fallback time.Duration) time.Duration {
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

type ServerConfig struct {
	Addr string `yaml:"addr"`
	Mode string `yaml:"mode"`
}

type DatabaseConfig struct {
	DSN         string `yaml:"dsn"`
	AutoMigrate *bool  `yaml:"auto_migrate"`
}

func (c DatabaseConfig) IsAutoMigrateEnabled() bool {
	return c.AutoMigrate == nil || *c.AutoMigrate
}

type LoggingConfig struct {
	Level      string            `yaml:"level"`
	Format     string            `yaml:"format"`
	Outputs    []string          `yaml:"outputs"`
	Service    string            `yaml:"service"`
	InstanceID string            `yaml:"instance_id"`
	File       LoggingFileConfig `yaml:"file"`
}

type LoggingFileConfig struct {
	Path       string `yaml:"path"`
	MaxSizeMB  int    `yaml:"max_size_mb"`
	MaxBackups int    `yaml:"max_backups"`
	MaxAgeDays int    `yaml:"max_age_days"`
	Compress   bool   `yaml:"compress"`
}

type AuthConfig struct {
	// DevTokenEnabled 开发桩；生产必须为 false。正式 JWT 优先。
	DevTokenEnabled bool      `yaml:"dev_token_enabled"`
	JWT             JWTConfig `yaml:"jwt"`
	RefreshTTL      string    `yaml:"refresh_ttl"`
}

type JWTConfig struct {
	Secret string `yaml:"secret"`
	Issuer string `yaml:"issuer"`
	TTL    string `yaml:"ttl"` // e.g. 15m
}

type I18nConfig struct {
	DefaultLanguage string `yaml:"default_language"` // 缺省语言；空则使用 zh-CN
	Dir             string `yaml:"dir"`              // 翻译文件目录，默认 "i18n"
}

type StorageConfig struct {
	Provider string             `yaml:"provider"` // local（默认）；s3/oss 后续扩展
	Local    StorageLocalConfig `yaml:"local"`
}

type StorageLocalConfig struct {
	RootDir string `yaml:"root_dir"`
}

func (j JWTConfig) Duration() time.Duration {
	if j.TTL == "" {
		return 15 * time.Minute
	}
	d, err := time.ParseDuration(j.TTL)
	if err != nil || d <= 0 {
		return 15 * time.Minute
	}
	return d
}

func (a AuthConfig) RefreshDuration() time.Duration {
	d, err := time.ParseDuration(a.RefreshTTL)
	if err != nil || d <= 0 {
		return 30 * 24 * time.Hour
	}
	return d
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	cfg.applyDefaults()
	cfg.applyEnvOverrides()
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Server.Addr == "" {
		c.Server.Addr = ":8080"
	}
	if c.Server.Mode == "" {
		c.Server.Mode = "debug"
	}
	if c.Logging.Level == "" {
		c.Logging.Level = "info"
	}
	if c.Logging.Format == "" {
		c.Logging.Format = "text"
	}
	if len(c.Logging.Outputs) == 0 {
		c.Logging.Outputs = []string{"stdout"}
	}
	if c.Logging.InstanceID == "" {
		c.Logging.InstanceID, _ = os.Hostname()
	}
	if c.Logging.File.MaxSizeMB <= 0 {
		c.Logging.File.MaxSizeMB = 100
	}
	if c.Logging.File.MaxBackups <= 0 {
		c.Logging.File.MaxBackups = 14
	}
	if c.Logging.File.MaxAgeDays <= 0 {
		c.Logging.File.MaxAgeDays = 14
	}
	if c.Auth.JWT.Issuer == "" {
		c.Auth.JWT.Issuer = "ainp"
	}
	if c.Auth.JWT.TTL == "" {
		c.Auth.JWT.TTL = "15m"
	}
	if c.Auth.RefreshTTL == "" {
		c.Auth.RefreshTTL = "720h"
	}
	if c.MCP.BaseURL == "" {
		c.MCP.BaseURL = "http://127.0.0.1" + c.Server.Addr
	}
	if c.MCP.WebBaseURL == "" {
		c.MCP.WebBaseURL = c.MCP.BaseURL
	}
	if c.StateFile == "" {
		c.StateFile = "configs/state.yaml"
	}
	if c.Storage.Provider == "" {
		c.Storage.Provider = "local"
	}
	if c.Storage.Local.RootDir == "" {
		c.Storage.Local.RootDir = "data/objects"
	}
	if c.Outbox.Transport == "" {
		c.Outbox.Transport = "postgres"
	}
	if c.Outbox.BatchSize <= 0 {
		c.Outbox.BatchSize = 32
	}
	if c.Outbox.PollInterval == "" {
		c.Outbox.PollInterval = "1s"
	}
	if c.Outbox.LockTimeout == "" {
		c.Outbox.LockTimeout = "30s"
	}
	if c.Outbox.MaxAttempts <= 0 {
		c.Outbox.MaxAttempts = 10
	}
	if c.Outbox.BackoffBase == "" {
		c.Outbox.BackoffBase = "1s"
	}
	if c.Outbox.BackoffMax == "" {
		c.Outbox.BackoffMax = "5m"
	}
	if c.Outbox.ShutdownTimeout == "" {
		c.Outbox.ShutdownTimeout = "15s"
	}
	if c.Redis.Addr == "" {
		c.Redis.Addr = "127.0.0.1:6379"
	}
	if c.Redis.PoolSize <= 0 {
		c.Redis.PoolSize = 10
	}
	if c.Redis.DialTimeout == "" {
		c.Redis.DialTimeout = "5s"
	}
	if c.Redis.ReadTimeout == "" {
		c.Redis.ReadTimeout = "3s"
	}
	if c.Redis.WriteTimeout == "" {
		c.Redis.WriteTimeout = "3s"
	}
	if c.Jobs.Concurrency <= 0 {
		c.Jobs.Concurrency = 10
	}
	if len(c.Jobs.Queues) == 0 {
		c.Jobs.Queues = map[string]int{
			"critical": 6, "default": 3, "file": 2, "notification": 2, "ai": 1,
		}
	}
	if c.Jobs.DefaultTimeout == "" {
		c.Jobs.DefaultTimeout = "5m"
	}
	if c.Jobs.MaxPayloadBytes <= 0 {
		c.Jobs.MaxPayloadBytes = 262144
	}
	if c.Jobs.ShutdownTimeout == "" {
		c.Jobs.ShutdownTimeout = "30s"
	}
	if c.Jobs.RecoveryInterval == "" {
		c.Jobs.RecoveryInterval = "30s"
	}
}

// applyEnvOverrides 环境变量优先级高于配置文件。
func (c *Config) applyEnvOverrides() {
	if service := os.Getenv("LOG_SERVICE"); service != "" {
		c.Logging.Service = service
	}
	if instanceID := os.Getenv("INSTANCE_ID"); instanceID != "" {
		c.Logging.InstanceID = instanceID
	}
	if path := os.Getenv("LOG_FILE_PATH"); path != "" {
		c.Logging.File.Path = path
	}
	if dsn := os.Getenv("DATABASE_DSN"); dsn != "" {
		c.Database.DSN = dsn
	}
	if secret := os.Getenv("JWT_SECRET"); secret != "" {
		c.Auth.JWT.Secret = secret
	}
	if root := os.Getenv("STORAGE_LOCAL_ROOT"); root != "" {
		c.Storage.Local.RootDir = root
	}
	if baseURL := os.Getenv("MCP_BASE_URL"); baseURL != "" {
		c.MCP.BaseURL = baseURL
		if os.Getenv("MCP_WEB_BASE_URL") == "" {
			c.MCP.WebBaseURL = baseURL
		}
	}
	if webBaseURL := os.Getenv("MCP_WEB_BASE_URL"); webBaseURL != "" {
		c.MCP.WebBaseURL = webBaseURL
	}
	if provider := os.Getenv("STORAGE_PROVIDER"); provider != "" {
		c.Storage.Provider = provider
	}
	if addr := os.Getenv("REDIS_ADDR"); addr != "" {
		c.Redis.Addr = addr
	}
	if pass := os.Getenv("REDIS_PASSWORD"); pass != "" {
		c.Redis.Password = pass
	}
	if user := os.Getenv("REDIS_USERNAME"); user != "" {
		c.Redis.Username = user
	}
	if key := os.Getenv("CREDENTIAL_ENCRYPTION_KEY"); key != "" {
		c.CredentialEncryptionKey = key
	} else if key := os.Getenv("AI_CREDENTIAL_ENCRYPTION_KEY"); key != "" {
		c.AI.CredentialEncryptionKey = key
	}
}

func (c *Config) EffectiveCredentialEncryptionKey() string {
	if c == nil {
		return ""
	}
	if c.CredentialEncryptionKey != "" {
		return c.CredentialEncryptionKey
	}
	return c.AI.CredentialEncryptionKey
}

func (c *Config) UsesDeprecatedCredentialEncryptionKey() bool {
	return c != nil && c.CredentialEncryptionKey == "" && c.AI.CredentialEncryptionKey != ""
}

func (c *Config) DeprecationWarnings() []string {
	if c.UsesDeprecatedCredentialEncryptionKey() {
		return []string{"deprecated credential encryption configuration in use; migrate to CREDENTIAL_ENCRYPTION_KEY or credential_encryption_key"}
	}
	return nil
}

// Validate 校验必填项；setup 模式（DSN 可为空）由调用方在 Load 后自行判断。
func (c *Config) Validate(requireDSN bool) error {
	if c.SandboxRunner.PollTimeout < 0 || c.SandboxRunner.PollTimeout > time.Minute || c.SandboxRunner.JobTimeout < 0 || c.SandboxRunner.JobTimeout > time.Hour || c.SandboxRunner.LeaseTTL < 0 || (c.SandboxRunner.LeaseTTL > 0 && c.SandboxRunner.LeaseTTL < time.Second) {
		return fmt.Errorf("invalid sandbox_runner poll/job/lease duration")
	}
	if c.SandboxRunner.HeartbeatTTL < 0 {
		return fmt.Errorf("sandbox_runner.heartbeat_ttl must be positive")
	}
	if requireDSN && c.Database.DSN == "" {
		return fmt.Errorf("database.dsn is required")
	}
	if c.Auth.JWT.Secret == "" {
		return fmt.Errorf("auth.jwt.secret is required")
	}
	if c.EffectiveCredentialEncryptionKey() == "" {
		return fmt.Errorf("credential_encryption_key is required")
	}
	if _, err := credential.NewAESGCMCipher(c.EffectiveCredentialEncryptionKey()); err != nil {
		return err
	}
	if duration, err := time.ParseDuration(c.Auth.JWT.TTL); err != nil || duration <= 0 {
		return fmt.Errorf("auth.jwt.ttl is invalid")
	}
	if duration, err := time.ParseDuration(c.Auth.RefreshTTL); err != nil || duration <= 0 {
		return fmt.Errorf("auth.refresh_ttl is invalid")
	}
	return nil
}
