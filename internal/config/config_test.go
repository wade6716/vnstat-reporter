package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	_ "time/tzdata"
)

func TestLoadFromEnvFileAndValidation(t *testing.T) {
	tmpDir := t.TempDir()
	envPath := filepath.Join(tmpDir, ".env")
	content := `
SERVER_NAME=hk-node-1
TRAFFIC_INTERFACE=eth0, wg0
RESET_DAY=15
TIMEZONE=Asia/Shanghai
VNSTAT_TIMEZONE=UTC
REPORT_MODE=yesterday
MONTHLY_LIMIT_GIB=500
BILLING_MODE=max
TRAFFIC_UNIT=gb
ALERT_THRESHOLDS=95,80,100
SCHEDULE_TIME=12:00,00:10,12:00
TELEGRAM_BOT_TOKEN=123:abc
TELEGRAM_CHAT_ID=1001,1002
TELEGRAM_TOPIC_ID=77
TELEGRAM_API_BASE=https://tg-proxy.example.com/
`
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}

	// Ensure clean env keys that might leak across tests
	for _, k := range []string{
		"SERVER_NAME", "TRAFFIC_INTERFACE", "RESET_DAY", "RESET_TIMEZONE", "TIMEZONE",
		"VNSTAT_TIMEZONE", "REPORT_MODE", "MONTHLY_LIMIT", "MONTHLY_LIMIT_GIB",
		"BILLING_MODE", "TRAFFIC_UNIT", "ALERT_THRESHOLDS", "SCHEDULE_TIME",
		"NOTIFY_CHANNELS", "SMTP_SERVER", "SMTP_USER", "SMTP_PASS", "RECEIVER_EMAIL",
		"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID", "TELEGRAM_TOPIC_ID", "TELEGRAM_API_BASE",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}

	cfg, err := Load(envPath, true)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.ServerName != "hk-node-1" {
		t.Errorf("ServerName = %q, want hk-node-1", cfg.ServerName)
	}
	if len(cfg.Interfaces) != 2 || cfg.Interfaces[0] != "eth0" || cfg.Interfaces[1] != "wg0" {
		t.Errorf("Interfaces = %v, want [eth0 wg0]", cfg.Interfaces)
	}
	if cfg.ResetTimezoneName != "Asia/Shanghai" {
		t.Errorf("ResetTimezoneName = %q, want Asia/Shanghai", cfg.ResetTimezoneName)
	}
	if cfg.MonthlyLimit != 500 {
		t.Errorf("MonthlyLimit = %g, want 500", cfg.MonthlyLimit)
	}
	if cfg.TrafficUnit != "GB" || cfg.UnitDivisor() != 1000*1000*1000 {
		t.Errorf("TrafficUnit = %q, divisor = %d", cfg.TrafficUnit, cfg.UnitDivisor())
	}
	if len(cfg.AlertThresholds) != 3 || cfg.AlertThresholds[0] != 80 || cfg.AlertThresholds[2] != 100 {
		t.Errorf("AlertThresholds = %v, want [80 95 100]", cfg.AlertThresholds)
	}
	if len(cfg.ScheduleTimes) != 2 || cfg.ScheduleTimes[0].String() != "00:10" || cfg.ScheduleTimes[1].String() != "12:00" {
		t.Errorf("ScheduleTimes = %v, want [00:10 12:00]", cfg.ScheduleTimes)
	}
	if cfg.Telegram.APIBase != "https://tg-proxy.example.com" {
		t.Errorf("Telegram.APIBase = %q", cfg.Telegram.APIBase)
	}
	if cfg.Telegram.TopicID == nil || *cfg.Telegram.TopicID != 77 {
		t.Errorf("Telegram.TopicID = %v, want 77", cfg.Telegram.TopicID)
	}
	if len(cfg.NotifyChannels) != 1 || cfg.NotifyChannels[0] != "telegram" {
		t.Errorf("NotifyChannels = %v, want [telegram]", cfg.NotifyChannels)
	}
}

func TestInvalidConfigsReturnConfigError(t *testing.T) {
	cases := []struct {
		name string
		env  string
	}{
		{"invalid reset day", "RESET_DAY=32\n"},
		{"invalid timezone", "RESET_TIMEZONE=Invalid/Zone\n"},
		{"invalid billing mode", "BILLING_MODE=invalid\n"},
		{"invalid schedule time", "SCHEDULE_TIME=25:00\n"},
		{"empty interfaces", "TRAFFIC_INTERFACE=\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			envPath := filepath.Join(tmpDir, ".env")
			if err := os.WriteFile(envPath, []byte(tc.env), 0o600); err != nil {
				t.Fatalf("write env: %v", err)
			}
			for _, k := range []string{"RESET_DAY", "RESET_TIMEZONE", "BILLING_MODE", "SCHEDULE_TIME", "TRAFFIC_INTERFACE"} {
				t.Setenv(k, "")
				os.Unsetenv(k)
			}
			_, err := Load(envPath, false)
			var cfgErr *ConfigError
			if !errors.As(err, &cfgErr) {
				t.Errorf("expected *ConfigError, got: %v", err)
			}
		})
	}
}
