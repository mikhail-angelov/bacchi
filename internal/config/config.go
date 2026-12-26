// Package config handles the application configuration.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// BackupSet describes one independent backup chain.
type BackupSet struct {
	Name    string   `yaml:"name"`
	Folders []string `yaml:"folders"`
	Exclude []string `yaml:"exclude"`
	SQLite  []string `yaml:"sqlite"`
}

// Config represents the application configuration.
type Config struct {
	S3 struct {
		Bucket          string `yaml:"bucket"`
		Region          string `yaml:"region"`
		Endpoint        string `yaml:"endpoint"`
		AccessKeyID     string `yaml:"access_key_id"`
		SecretAccessKey string `yaml:"secret_access_key"`
		Prefix          string `yaml:"prefix"`
	} `yaml:"s3"`
	Backups    []BackupSet `yaml:"backups"`
	Encryption struct {
		Passphrase string `yaml:"passphrase"`
		Enabled    bool   `yaml:"enabled"`
	} `yaml:"encryption"`
	Retention struct {
		Enabled bool `yaml:"enabled"`
		Daily   int  `yaml:"daily"`
		Monthly int  `yaml:"monthly"`
	} `yaml:"retention"`
	Telegram struct {
		BotToken string `yaml:"bot_token"`
		ChatID   string `yaml:"chat_id"`
		Enabled  bool   `yaml:"enabled"`
	} `yaml:"telegram"`
	Email struct {
		Enabled  bool     `yaml:"enabled"`
		SMTPHost string   `yaml:"smtp_host"`
		SMTPPort string   `yaml:"smtp_port"`
		From     string   `yaml:"from"`
		To       []string `yaml:"to"`
		Username string   `yaml:"username"`
		Password string   `yaml:"password"`
	} `yaml:"email"`
	Schedule string `yaml:"schedule"` // Cron format
}

// LoadConfig loads the configuration from a YAML file.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	// Set defaults
	if cfg.Retention.Daily == 0 {
		cfg.Retention.Daily = 10
	}
	if cfg.Retention.Monthly == 0 {
		cfg.Retention.Monthly = 1
	}
	if cfg.Schedule == "" {
		cfg.Schedule = "0 1 * * *" // Daily at 01:00 UTC
	}

	return &cfg, nil
}
