// Package config handles loading and validating configuration from .env files and environment variables.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wade6716/vnstat-reporter/internal/dotenv"
)

var (
	ValidBillingModes = []string{"both", "max", "tx", "rx"}
	ValidUnits        = []string{"GiB", "GB"}
	ValidReportModes  = []string{"today", "yesterday"}
	ValidLangs        = []string{"zh", "en"}
	ValidChannels     = []string{"email", "telegram"}
)

// ConfigError is returned when configuration is invalid or incomplete.
type ConfigError struct {
	Message string
}

func (e *ConfigError) Error() string {
	return e.Message
}

func configErrf(format string, args ...any) error {
	return &ConfigError{Message: fmt.Sprintf(format, args...)}
}

// ScheduleTime represents an HH:MM daily schedule time.
type ScheduleTime struct {
	Hour   int
	Minute int
}

// String formats ScheduleTime as HH:MM.
func (s ScheduleTime) String() string {
	return fmt.Sprintf("%02d:%02d", s.Hour, s.Minute)
}

// EmailConfig holds SMTP email notification settings.
type EmailConfig struct {
	Server    string
	Port      int
	User      string
	Password  string
	Receivers []string
	FromName  string
	UseHTML   bool
	Timeout   int
}

// IsConfigured reports whether all mandatory SMTP fields are set.
func (e EmailConfig) IsConfigured() bool {
	return e.Server != "" && e.User != "" && e.Password != "" && len(e.Receivers) > 0
}

// TelegramConfig holds Telegram Bot notification settings.
type TelegramConfig struct {
	BotToken            string
	ChatIDs             []string
	TopicID             *int
	APIBase             string
	Proxy               string
	DisableNotification bool
	Timeout             int
}

// IsConfigured reports whether all mandatory Telegram fields are set.
func (t TelegramConfig) IsConfigured() bool {
	return t.BotToken != "" && len(t.ChatIDs) > 0
}

// Config holds the complete validated runtime configuration.
type Config struct {
	ServerName string
	Interfaces []string
	VnstatBin  string

	ResetDay             int
	ResetTimezoneName    string
	ResetTZ              *time.Location
	VnstatTZ             *time.Location
	ReportMode           string
	SendPrevCycleOnReset bool

	MonthlyLimit         float64
	BillingMode          string
	TrafficUnit          string
	AlertThresholds      []float64
	DailySurgeMultiplier float64
	DailySurgeMin        float64
	TrendDays            int
	ReportLang           string

	NotifyChannels []string
	Email          EmailConfig
	Telegram       TelegramConfig

	RetryCount     int
	RetryDelay     float64
	LogFile        string
	ScheduleTimes  []ScheduleTime
	RunOnStart     bool
	ExtraEnvSource string
}

// UnitDivisor returns 1024^3 for GiB or 1000^3 for GB.
func (c Config) UnitDivisor() int64 {
	if c.TrafficUnit == "GiB" {
		return 1024 * 1024 * 1024
	}
	return 1000 * 1000 * 1000
}

// ValidateChannels validates and returns active notification channels.
func (c Config) ValidateChannels(selectedChannels []string) ([]string, error) {
	channels := c.NotifyChannels
	if selectedChannels != nil {
		channels = selectedChannels
	}
	if len(channels) == 0 {
		return nil, configErrf(
			"No notification channels configured. " +
				"Please configure Email (SMTP_*) or Telegram (TELEGRAM_*) in your .env file.",
		)
	}
	for _, ch := range channels {
		if !slices.Contains(ValidChannels, ch) {
			return nil, configErrf("Unsupported notification channel: %q. Choose from %v.", ch, ValidChannels)
		}
		if ch == "email" && !c.Email.IsConfigured() {
			return nil, configErrf(
				"Email channel is enabled but SMTP_SERVER, SMTP_USER, SMTP_PASS, or RECEIVER_EMAIL is missing.",
			)
		}
		if ch == "telegram" && !c.Telegram.IsConfigured() {
			return nil, configErrf(
				"Telegram channel is enabled but TELEGRAM_BOT_TOKEN or TELEGRAM_CHAT_ID is missing.",
			)
		}
	}
	out := make([]string, len(channels))
	copy(out, channels)
	return out, nil
}

func parseBool(raw string, defaultVal bool) (bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultVal, nil
	}
	switch strings.ToLower(trimmed) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, configErrf("Invalid boolean value: %q", raw)
	}
}

func parseInt(raw string, defaultVal int, name string) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultVal, nil
	}
	val, err := strconv.Atoi(trimmed)
	if err != nil {
		return 0, configErrf("%s must be an integer, got: %q", name, raw)
	}
	return val, nil
}

func parseOptionalInt(raw string, name string) (*int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	val, err := strconv.Atoi(trimmed)
	if err != nil {
		return nil, configErrf("%s must be an integer, got: %q", name, raw)
	}
	return &val, nil
}

func parseFloat(raw string, defaultVal float64, name string) (float64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultVal, nil
	}
	val, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return 0, configErrf("%s must be a number, got: %q", name, raw)
	}
	return val, nil
}

func parseCSV(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	var out []string
	for _, p := range parts {
		if item := strings.TrimSpace(p); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func loadLocation(name string, envName string) (*time.Location, error) {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, configErrf(
			"Invalid timezone for %s: %q. Use an IANA timezone name such as 'UTC', 'Asia/Shanghai', or 'America/Los_Angeles'.",
			envName, name,
		)
	}
	return loc, nil
}

func parseScheduleTimes(raw string) ([]ScheduleTime, error) {
	items := parseCSV(raw)
	if len(items) == 0 {
		return []ScheduleTime{{Hour: 0, Minute: 10}}, nil
	}
	seen := make(map[ScheduleTime]struct{})
	var parsed []ScheduleTime
	for _, item := range items {
		parts := strings.Split(item, ":")
		if len(parts) != 2 {
			return nil, configErrf("SCHEDULE_TIME entries must use HH:MM format, got: %q", item)
		}
		hour, errH := strconv.Atoi(strings.TrimSpace(parts[0]))
		minute, errM := strconv.Atoi(strings.TrimSpace(parts[1]))
		if errH != nil || errM != nil {
			return nil, configErrf("SCHEDULE_TIME entries must use HH:MM format, got: %q", item)
		}
		if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
			return nil, configErrf("SCHEDULE_TIME out of range (00:00-23:59), got: %q", item)
		}
		st := ScheduleTime{Hour: hour, Minute: minute}
		if _, exists := seen[st]; !exists {
			seen[st] = struct{}{}
			parsed = append(parsed, st)
		}
	}
	sort.Slice(parsed, func(i, j int) bool {
		if parsed[i].Hour != parsed[j].Hour {
			return parsed[i].Hour < parsed[j].Hour
		}
		return parsed[i].Minute < parsed[j].Minute
	})
	return parsed, nil
}

func envWithDefault(key, defaultVal string) string {
	if val, ok := os.LookupEnv(key); ok {
		return val
	}
	return defaultVal
}

func findDefaultEnvFile() string {
	if info, err := os.Stat(".env"); err == nil && !info.IsDir() {
		if abs, err := filepath.Abs(".env"); err == nil {
			return abs
		}
		return ".env"
	}
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), ".env")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// Load loads and validates configuration from `.env` and process environment variables.
func Load(envPath string, requireChannel bool) (Config, error) {
	var envSource string
	if envPath != "" {
		if err := dotenv.Load(envPath, true); err != nil {
			return Config{}, configErrf("Failed to load env file %q: %v", envPath, err)
		}
		envSource = envPath
	} else if defaultEnv := findDefaultEnvFile(); defaultEnv != "" {
		if err := dotenv.Load(defaultEnv, false); err != nil {
			return Config{}, configErrf("Failed to load env file %q: %v", defaultEnv, err)
		}
		envSource = defaultEnv
	}

	serverName := strings.TrimSpace(os.Getenv("SERVER_NAME"))
	if serverName == "" {
		if host, err := os.Hostname(); err == nil && host != "" {
			serverName = host
		} else {
			serverName = "localhost"
		}
	}

	interfaces := parseCSV(envWithDefault("TRAFFIC_INTERFACE", "eth0"))
	if len(interfaces) == 0 {
		return Config{}, configErrf("TRAFFIC_INTERFACE must specify at least one network interface.")
	}

	vnstatBin := strings.TrimSpace(os.Getenv("VNSTAT_BIN"))
	if vnstatBin == "" {
		vnstatBin = "vnstat"
	}

	resetDay, err := parseInt(os.Getenv("RESET_DAY"), 1, "RESET_DAY")
	if err != nil {
		return Config{}, err
	}
	if resetDay < 1 || resetDay > 31 {
		return Config{}, configErrf("RESET_DAY must be between 1 and 31, got: %d", resetDay)
	}

	resetTZName := strings.TrimSpace(os.Getenv("RESET_TIMEZONE"))
	if resetTZName == "" {
		resetTZName = strings.TrimSpace(os.Getenv("TIMEZONE"))
	}
	if resetTZName == "" {
		resetTZName = "UTC"
	}
	resetTZ, err := loadLocation(resetTZName, "RESET_TIMEZONE")
	if err != nil {
		return Config{}, err
	}

	vnstatTZName := strings.TrimSpace(os.Getenv("VNSTAT_TIMEZONE"))
	vnstatTZ := time.Local
	if vnstatTZName != "" {
		vnstatTZ, err = loadLocation(vnstatTZName, "VNSTAT_TIMEZONE")
		if err != nil {
			return Config{}, err
		}
	}

	reportMode := strings.ToLower(strings.TrimSpace(os.Getenv("REPORT_MODE")))
	if reportMode == "" {
		reportMode = "today"
	}
	if !slices.Contains(ValidReportModes, reportMode) {
		return Config{}, configErrf("REPORT_MODE must be one of %v, got: %q", ValidReportModes, reportMode)
	}

	sendPrevCycleOnReset, err := parseBool(os.Getenv("SEND_PREV_CYCLE_ON_RESET"), true)
	if err != nil {
		return Config{}, err
	}

	limitRaw := os.Getenv("MONTHLY_LIMIT")
	if strings.TrimSpace(limitRaw) == "" {
		limitRaw = os.Getenv("MONTHLY_LIMIT_GIB")
	}
	monthlyLimit, err := parseFloat(limitRaw, 0.0, "MONTHLY_LIMIT")
	if err != nil {
		return Config{}, err
	}
	if monthlyLimit < 0 {
		return Config{}, configErrf("MONTHLY_LIMIT cannot be negative, got: %g", monthlyLimit)
	}

	billingMode := strings.ToLower(strings.TrimSpace(os.Getenv("BILLING_MODE")))
	if billingMode == "" {
		billingMode = "both"
	}
	if !slices.Contains(ValidBillingModes, billingMode) {
		return Config{}, configErrf("BILLING_MODE must be one of %v, got: %q", ValidBillingModes, billingMode)
	}

	trafficUnitRaw := strings.TrimSpace(os.Getenv("TRAFFIC_UNIT"))
	if trafficUnitRaw == "" {
		trafficUnitRaw = "GiB"
	}
	trafficUnit := trafficUnitRaw
	switch strings.ToLower(trafficUnitRaw) {
	case "gib":
		trafficUnit = "GiB"
	case "gb":
		trafficUnit = "GB"
	}
	if !slices.Contains(ValidUnits, trafficUnit) {
		return Config{}, configErrf("TRAFFIC_UNIT must be one of %v, got: %q", ValidUnits, trafficUnitRaw)
	}

	thresholdsRaw := parseCSV(envWithDefault("ALERT_THRESHOLDS", "80,95,100"))
	thresholds := make([]float64, 0, len(thresholdsRaw))
	for _, item := range thresholdsRaw {
		val, err := parseFloat(item, 0.0, "ALERT_THRESHOLDS")
		if err != nil {
			return Config{}, err
		}
		if val <= 0 {
			return Config{}, configErrf("ALERT_THRESHOLDS values must be positive, got: %g", val)
		}
		thresholds = append(thresholds, val)
	}
	sort.Float64s(thresholds)

	dailySurgeMultiplier, err := parseFloat(os.Getenv("DAILY_SURGE_MULTIPLIER"), 3.0, "DAILY_SURGE_MULTIPLIER")
	if err != nil {
		return Config{}, err
	}
	if dailySurgeMultiplier < 0 {
		return Config{}, configErrf("DAILY_SURGE_MULTIPLIER cannot be negative.")
	}

	dailySurgeMin, err := parseFloat(os.Getenv("DAILY_SURGE_MIN"), 5.0, "DAILY_SURGE_MIN")
	if err != nil {
		return Config{}, err
	}
	if dailySurgeMin < 0 {
		return Config{}, configErrf("DAILY_SURGE_MIN cannot be negative.")
	}

	trendDays, err := parseInt(os.Getenv("TREND_DAYS"), 7, "TREND_DAYS")
	if err != nil {
		return Config{}, err
	}
	if trendDays < 0 {
		return Config{}, configErrf("TREND_DAYS cannot be negative.")
	}

	reportLang := strings.ToLower(strings.TrimSpace(os.Getenv("REPORT_LANG")))
	if reportLang == "" {
		reportLang = "zh"
	}
	if !slices.Contains(ValidLangs, reportLang) {
		return Config{}, configErrf("REPORT_LANG must be one of %v, got: %q", ValidLangs, reportLang)
	}

	smtpPort, err := parseInt(os.Getenv("SMTP_PORT"), 465, "SMTP_PORT")
	if err != nil {
		return Config{}, err
	}
	smtpUseHTML, err := parseBool(os.Getenv("SMTP_USE_HTML"), true)
	if err != nil {
		return Config{}, err
	}
	smtpTimeout, err := parseInt(os.Getenv("SMTP_TIMEOUT"), 30, "SMTP_TIMEOUT")
	if err != nil {
		return Config{}, err
	}
	smtpFromName := strings.TrimSpace(os.Getenv("SMTP_FROM_NAME"))
	if smtpFromName == "" {
		smtpFromName = "vnStat Reporter"
	}

	emailCfg := EmailConfig{
		Server:    strings.TrimSpace(os.Getenv("SMTP_SERVER")),
		Port:      smtpPort,
		User:      strings.TrimSpace(os.Getenv("SMTP_USER")),
		Password:  strings.TrimSpace(os.Getenv("SMTP_PASS")),
		Receivers: parseCSV(os.Getenv("RECEIVER_EMAIL")),
		FromName:  smtpFromName,
		UseHTML:   smtpUseHTML,
		Timeout:   smtpTimeout,
	}

	tgAPIBase := strings.TrimRight(strings.TrimSpace(os.Getenv("TELEGRAM_API_BASE")), "/")
	if tgAPIBase == "" {
		tgAPIBase = "https://api.telegram.org"
	}
	tgTopicID, err := parseOptionalInt(os.Getenv("TELEGRAM_TOPIC_ID"), "TELEGRAM_TOPIC_ID")
	if err != nil {
		return Config{}, err
	}
	tgDisableNotif, err := parseBool(os.Getenv("TELEGRAM_DISABLE_NOTIFICATION"), false)
	if err != nil {
		return Config{}, err
	}
	tgTimeout, err := parseInt(os.Getenv("TELEGRAM_TIMEOUT"), 20, "TELEGRAM_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	telegramCfg := TelegramConfig{
		BotToken:            strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		ChatIDs:             parseCSV(os.Getenv("TELEGRAM_CHAT_ID")),
		TopicID:             tgTopicID,
		APIBase:             tgAPIBase,
		Proxy:               strings.TrimSpace(os.Getenv("TELEGRAM_PROXY")),
		DisableNotification: tgDisableNotif,
		Timeout:             tgTimeout,
	}

	channelsRaw := parseCSV(os.Getenv("NOTIFY_CHANNELS"))
	var notifyChannels []string
	if len(channelsRaw) > 0 {
		for _, ch := range channelsRaw {
			notifyChannels = append(notifyChannels, strings.ToLower(ch))
		}
	} else {
		if emailCfg.IsConfigured() {
			notifyChannels = append(notifyChannels, "email")
		}
		if telegramCfg.IsConfigured() {
			notifyChannels = append(notifyChannels, "telegram")
		}
	}

	retryCount, err := parseInt(os.Getenv("RETRY_COUNT"), 3, "RETRY_COUNT")
	if err != nil {
		return Config{}, err
	}
	if retryCount < 1 {
		retryCount = 1
	}

	retryDelay, err := parseFloat(os.Getenv("RETRY_DELAY"), 5.0, "RETRY_DELAY")
	if err != nil {
		return Config{}, err
	}
	if retryDelay < 0 {
		retryDelay = 0
	}

	logFile := strings.TrimSpace(os.Getenv("LOG_FILE"))
	scheduleTimes, err := parseScheduleTimes(os.Getenv("SCHEDULE_TIME"))
	if err != nil {
		return Config{}, err
	}

	runOnStart, err := parseBool(os.Getenv("RUN_ON_START"), false)
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		ServerName:           serverName,
		Interfaces:           interfaces,
		VnstatBin:            vnstatBin,
		ResetDay:             resetDay,
		ResetTimezoneName:    resetTZName,
		ResetTZ:              resetTZ,
		VnstatTZ:             vnstatTZ,
		ReportMode:           reportMode,
		SendPrevCycleOnReset: sendPrevCycleOnReset,
		MonthlyLimit:         monthlyLimit,
		BillingMode:          billingMode,
		TrafficUnit:          trafficUnit,
		AlertThresholds:      thresholds,
		DailySurgeMultiplier: dailySurgeMultiplier,
		DailySurgeMin:        dailySurgeMin,
		TrendDays:            trendDays,
		ReportLang:           reportLang,
		NotifyChannels:       notifyChannels,
		Email:                emailCfg,
		Telegram:             telegramCfg,
		RetryCount:           retryCount,
		RetryDelay:           retryDelay,
		LogFile:              logFile,
		ScheduleTimes:        scheduleTimes,
		RunOnStart:           runOnStart,
		ExtraEnvSource:       envSource,
	}

	if requireChannel {
		if _, err := cfg.ValidateChannels(nil); err != nil {
			return Config{}, err
		}
	}

	return cfg, nil
}
