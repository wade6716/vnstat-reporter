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
		"SERVER_NAME", "TRAFFIC_INTERFACE", "RESET_DAY", "RESET_TIMEZONE", "REPORT_TIMEZONE", "TIMEZONE",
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
	if cfg.ReportTimezoneName != "Asia/Shanghai" || cfg.HasSeparateReportTimezone() {
		t.Errorf("ReportTimezoneName = %q, HasSeparate = %v, want Asia/Shanghai / false", cfg.ReportTimezoneName, cfg.HasSeparateReportTimezone())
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
		{"invalid report timezone", "REPORT_TIMEZONE=Invalid/Zone\n"},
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
			for _, k := range []string{"RESET_DAY", "RESET_TIMEZONE", "REPORT_TIMEZONE", "TIMEZONE", "BILLING_MODE", "SCHEDULE_TIME", "TRAFFIC_INTERFACE"} {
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

func TestReportTimezoneDefaultsCustomAndInvalid(t *testing.T) {
	clearEnv := func() {
		for _, k := range []string{"RESET_TIMEZONE", "REPORT_TIMEZONE", "TIMEZONE"} {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}

	// Default fallback to RESET_TIMEZONE when REPORT_TIMEZONE is omitted/blank
	clearEnv()
	tmpDir := t.TempDir()
	fallbackEnv := filepath.Join(tmpDir, "fallback.env")
	if err := os.WriteFile(fallbackEnv, []byte("RESET_TIMEZONE=America/Toronto\nREPORT_TIMEZONE=  \n"), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	cfgFallback, err := Load(fallbackEnv, false)
	if err != nil {
		t.Fatalf("Load fallback: %v", err)
	}
	if cfgFallback.ResetTimezoneName != "America/Toronto" || cfgFallback.ReportTimezoneName != "America/Toronto" {
		t.Errorf("got reset=%q report=%q, want both America/Toronto", cfgFallback.ResetTimezoneName, cfgFallback.ReportTimezoneName)
	}
	if cfgFallback.ReportTZ != cfgFallback.ResetTZ {
		t.Errorf("expected ReportTZ to reuse ResetTZ when REPORT_TIMEZONE is blank")
	}
	if cfgFallback.HasSeparateReportTimezone() {
		t.Errorf("HasSeparateReportTimezone() = true, want false")
	}

	// Explicit REPORT_TIMEZONE decoupled from RESET_TIMEZONE
	clearEnv()
	customEnv := filepath.Join(tmpDir, "custom.env")
	if err := os.WriteFile(customEnv, []byte("RESET_TIMEZONE=America/Toronto\nREPORT_TIMEZONE=Asia/Shanghai\n"), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	cfgCustom, err := Load(customEnv, false)
	if err != nil {
		t.Fatalf("Load custom: %v", err)
	}
	if cfgCustom.ResetTimezoneName != "America/Toronto" || cfgCustom.ReportTimezoneName != "Asia/Shanghai" {
		t.Errorf("got reset=%q report=%q", cfgCustom.ResetTimezoneName, cfgCustom.ReportTimezoneName)
	}
	if cfgCustom.ResetTZ.String() != "America/Toronto" || cfgCustom.ReportTZ.String() != "Asia/Shanghai" {
		t.Errorf("got locations reset=%s report=%s", cfgCustom.ResetTZ, cfgCustom.ReportTZ)
	}
	if !cfgCustom.HasSeparateReportTimezone() {
		t.Errorf("HasSeparateReportTimezone() = false, want true")
	}

	// Invalid REPORT_TIMEZONE returns *ConfigError
	clearEnv()
	badEnv := filepath.Join(tmpDir, "bad.env")
	if err := os.WriteFile(badEnv, []byte("RESET_TIMEZONE=America/Toronto\nREPORT_TIMEZONE=Mars/Olympus\n"), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	_, err = Load(badEnv, false)
	var cfgErr *ConfigError
	if !errors.As(err, &cfgErr) {
		t.Errorf("expected *ConfigError for invalid REPORT_TIMEZONE, got: %v", err)
	}
}

func TestTelegramInteractiveConfig(t *testing.T) {
	t.Setenv("TELEGRAM_INTERACTIVE", "")
	os.Unsetenv("TELEGRAM_INTERACTIVE")

	tmpDir := t.TempDir()
	defEnv := filepath.Join(tmpDir, "def.env")
	if err := os.WriteFile(defEnv, []byte(""), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	cfgDef, err := Load(defEnv, false)
	if err != nil {
		t.Fatalf("Load default: %v", err)
	}
	if !cfgDef.Telegram.Interactive {
		t.Errorf("default Telegram.Interactive = false, want true")
	}

	offEnv := filepath.Join(tmpDir, "off.env")
	if err := os.WriteFile(offEnv, []byte("TELEGRAM_INTERACTIVE=false\n"), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	cfgOff, err := Load(offEnv, false)
	if err != nil {
		t.Fatalf("Load off: %v", err)
	}
	if cfgOff.Telegram.Interactive {
		t.Errorf("Telegram.Interactive = true, want false")
	}

	badEnv := filepath.Join(tmpDir, "bad.env")
	if err := os.WriteFile(badEnv, []byte("TELEGRAM_INTERACTIVE=notabool\n"), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	_, err = Load(badEnv, false)
	var cfgErr *ConfigError
	if !errors.As(err, &cfgErr) {
		t.Errorf("expected *ConfigError for invalid TELEGRAM_INTERACTIVE, got: %v", err)
	}
}

func clearAnomalyEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"ANOMALY_ENABLED", "ANOMALY_CHECK_INTERVAL", "ANOMALY_WINDOW",
		"ANOMALY_BASELINE_HOURS", "ANOMALY_MULTIPLIER", "ANOMALY_MIN_TRAFFIC",
		"ANOMALY_ABS_LIMIT", "ANOMALY_MIN_SAMPLES", "ANOMALY_CONSECUTIVE_HITS",
		"ANOMALY_COOLDOWN", "ANOMALY_ESCALATION_FACTOR", "ANOMALY_NOTIFY_RECOVERY",
		"ANOMALY_NOTIFY_CHANNELS", "ANOMALY_STATE_FILE",
		"NOTIFY_CHANNELS", "SMTP_SERVER", "SMTP_USER", "SMTP_PASS", "RECEIVER_EMAIL",
		"TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func TestAnomalyConfigDefaultsCustomAndChannelResolution(t *testing.T) {
	clearAnomalyEnv(t)

	// Defaults
	tmpDir := t.TempDir()
	emptyEnv := filepath.Join(tmpDir, "default.env")
	if err := os.WriteFile(emptyEnv, []byte(""), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	cfgDef, err := Load(emptyEnv, false)
	if err != nil {
		t.Fatalf("Load defaults: %v", err)
	}
	if cfgDef.Anomaly.Enabled {
		t.Errorf("default Anomaly.Enabled = true, want false")
	}
	if cfgDef.Anomaly.CheckInterval.Minutes() != 5 || cfgDef.Anomaly.Window.Minutes() != 15 {
		t.Errorf("default CheckInterval=%s Window=%s, want 5m/15m", cfgDef.Anomaly.CheckInterval, cfgDef.Anomaly.Window)
	}
	if cfgDef.Anomaly.BaselineHours != 24 || cfgDef.Anomaly.Multiplier != 5.0 || cfgDef.Anomaly.MinTraffic != 1.0 {
		t.Errorf("unexpected anomaly defaults: %+v", cfgDef.Anomaly)
	}
	if cfgDef.Anomaly.Cooldown.Minutes() != 60 || cfgDef.Anomaly.EscalationFactor != 2.0 || !cfgDef.Anomaly.NotifyRecovery {
		t.Errorf("unexpected cooldown/recovery defaults: %+v", cfgDef.Anomaly)
	}

	// Custom with integer minutes & duration strings + channel override
	clearAnomalyEnv(t)
	customEnv := filepath.Join(tmpDir, "custom.env")
	content := `
ANOMALY_ENABLED=true
ANOMALY_CHECK_INTERVAL=10
ANOMALY_WINDOW=1h
ANOMALY_BASELINE_HOURS=48
ANOMALY_MULTIPLIER=4.5
ANOMALY_MIN_TRAFFIC=2.5
ANOMALY_ABS_LIMIT=20
ANOMALY_MIN_SAMPLES=4
ANOMALY_CONSECUTIVE_HITS=2
ANOMALY_COOLDOWN=90
ANOMALY_ESCALATION_FACTOR=1.8
ANOMALY_NOTIFY_RECOVERY=false
ANOMALY_NOTIFY_CHANNELS=email
ANOMALY_STATE_FILE=/tmp/custom-anomaly.json
SMTP_SERVER=smtp.example.com
SMTP_USER=bot@example.com
SMTP_PASS=secret
RECEIVER_EMAIL=ops@example.com
TELEGRAM_BOT_TOKEN=123:abc
TELEGRAM_CHAT_ID=1001
`
	if err := os.WriteFile(customEnv, []byte(content), 0o600); err != nil {
		t.Fatalf("write env: %v", err)
	}
	cfg, err := Load(customEnv, true)
	if err != nil {
		t.Fatalf("Load custom: %v", err)
	}
	if !cfg.Anomaly.Enabled || cfg.Anomaly.CheckInterval.Minutes() != 10 || cfg.Anomaly.Window.Hours() != 1 {
		t.Errorf("custom anomaly timing mismatch: %+v", cfg.Anomaly)
	}
	if cfg.Anomaly.AbsLimit != 20 || cfg.Anomaly.ConsecutiveHits != 2 || cfg.Anomaly.Cooldown.Minutes() != 90 {
		t.Errorf("custom anomaly threshold mismatch: %+v", cfg.Anomaly)
	}
	if cfg.Anomaly.NotifyRecovery {
		t.Errorf("NotifyRecovery = true, want false")
	}
	if cfg.Anomaly.StateFile != "/tmp/custom-anomaly.json" {
		t.Errorf("StateFile = %q", cfg.Anomaly.StateFile)
	}

	// Default report channels has both email and telegram; anomaly channels resolves to email only
	chAnomaly, err := cfg.ResolveAnomalyChannels(nil)
	if err != nil {
		t.Fatalf("ResolveAnomalyChannels: %v", err)
	}
	if len(chAnomaly) != 1 || chAnomaly[0] != "email" {
		t.Errorf("ResolveAnomalyChannels(nil) = %v, want [email]", chAnomaly)
	}
	// CLI override takes precedence
	chOverride, err := cfg.ResolveAnomalyChannels([]string{"telegram"})
	if err != nil {
		t.Fatalf("ResolveAnomalyChannels override: %v", err)
	}
	if len(chOverride) != 1 || chOverride[0] != "telegram" {
		t.Errorf("ResolveAnomalyChannels([telegram]) = %v, want [telegram]", chOverride)
	}
}

func TestInvalidAnomalyConfigs(t *testing.T) {
	cases := []struct {
		name string
		env  string
	}{
		{"interval too short", "ANOMALY_CHECK_INTERVAL=30s\n"},
		{"window under 5m", "ANOMALY_WINDOW=3m\n"},
		{"window not multiple of 5m", "ANOMALY_WINDOW=12m\n"},
		{"window over 1h not multiple of 1h", "ANOMALY_WINDOW=90m\n"},
		{"enabled with both rules disabled", "ANOMALY_ENABLED=true\nANOMALY_MULTIPLIER=0\nANOMALY_ABS_LIMIT=0\n"},
		{"negative multiplier", "ANOMALY_MULTIPLIER=-1\n"},
		{"unsupported anomaly channel", "ANOMALY_NOTIFY_CHANNELS=slack\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearAnomalyEnv(t)
			tmpDir := t.TempDir()
			envPath := filepath.Join(tmpDir, ".env")
			if err := os.WriteFile(envPath, []byte(tc.env), 0o600); err != nil {
				t.Fatalf("write env: %v", err)
			}
			_, err := Load(envPath, false)
			var cfgErr *ConfigError
			if !errors.As(err, &cfgErr) {
				t.Errorf("expected *ConfigError for %s, got: %v", tc.name, err)
			}
		})
	}
}
