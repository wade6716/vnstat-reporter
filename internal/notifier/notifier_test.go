package notifier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/wade6716/vnstat-reporter/internal/analytics"
	"github.com/wade6716/vnstat-reporter/internal/anomaly"
	"github.com/wade6716/vnstat-reporter/internal/billing"
	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/vnstat"
)

const gib int64 = 1024 * 1024 * 1024

func sampleReport(t *testing.T, statusUsageGiB int64) (config.Config, analytics.TrafficReport) {
	t.Helper()
	topic := 42
	cfg := config.Config{
		ServerName:           "test-node",
		Interfaces:           []string{"eth0"},
		VnstatBin:            "vnstat",
		ResetDay:             1,
		ResetTimezoneName:    "UTC",
		ResetTZ:              time.UTC,
		VnstatTZ:             time.UTC,
		ReportMode:           "today",
		SendPrevCycleOnReset: true,
		MonthlyLimit:         100.0,
		BillingMode:          "both",
		TrafficUnit:          "GiB",
		AlertThresholds:      []float64{80.0, 95.0, 100.0},
		DailySurgeMultiplier: 3.0,
		DailySurgeMin:        5.0,
		TrendDays:            7,
		ReportLang:           "en",
		NotifyChannels:       []string{"email", "telegram"},
		Email: config.EmailConfig{
			Server:    "smtp.example.com",
			Port:      465,
			User:      "bot@example.com",
			Password:  "super-secret-pass",
			Receivers: []string{"a@example.com", "b@example.com"},
			FromName:  "vnStat Reporter",
			UseHTML:   true,
			Timeout:   30,
		},
		Telegram: config.TelegramConfig{
			BotToken:            "123456:SECRET_TOKEN_XYZ",
			ChatIDs:             []string{"1001", "1002"},
			TopicID:             &topic,
			APIBase:             "https://api.telegram.org",
			DisableNotification: true,
			Timeout:             20,
		},
		RetryCount: 3,
		RetryDelay: 0,
	}

	cycle, err := billing.GetBillingCycle(billing.NewDate(2026, time.December, 5), 1)
	if err != nil {
		t.Fatalf("GetBillingCycle: %v", err)
	}
	perDay := (statusUsageGiB * gib) / 5
	dailyRecords := make(map[billing.Date]vnstat.TrafficBytes)
	for d := 1; d <= 5; d++ {
		dailyRecords[billing.NewDate(2026, time.December, d)] = vnstat.TrafficBytes{Rx: perDay}
	}
	iface := vnstat.InterfaceTraffic{
		Interface:         "eth0",
		CycleTotal:        vnstat.TrafficBytes{Rx: statusUsageGiB * gib},
		DailyRecords:      dailyRecords,
		ExactSingleDays:   map[billing.Date]vnstat.TrafficBytes{},
		TimezonePrecision: "exact",
	}
	report, err := analytics.BuildReport(cfg, cycle, []vnstat.InterfaceTraffic{iface}, time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC), "today", nil)
	if err != nil {
		t.Fatalf("BuildReport: %v", err)
	}
	return cfg, report
}

func TestTelegramSplitLongMessage(t *testing.T) {
	var lines []string
	for i := 0; i < 120; i++ {
		lines = append(lines, fmt.Sprintf("line %04d 流量%s", i, strings.Repeat("x", 50)))
	}
	longText := strings.Join(lines, "\n")
	chunks := SplitTelegramMessage(longText, 1000)
	if len(chunks) <= 1 {
		t.Fatalf("expected multiple chunks, got %d", len(chunks))
	}
	for idx, ch := range chunks {
		if utf8.RuneCountInString(ch) > 1000 {
			t.Errorf("chunk %d exceeds 1000 runes: %d", idx, utf8.RuneCountInString(ch))
		}
		if !utf8.ValidString(ch) {
			t.Errorf("chunk %d is not valid UTF-8", idx)
		}
	}
	if strings.Join(chunks, "") != longText {
		t.Errorf("rejoined chunks do not match original text")
	}
}

func TestTelegramSendPayloadAndSilentOverrideOnAlert(t *testing.T) {
	var mu sync.Mutex
	var captured []map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		captured = append(captured, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer srv.Close()

	// Normal report -> silent respected
	cfg, reportOK := sampleReport(t, 10)
	cfg.Telegram.APIBase = srv.URL
	if err := SendTelegramReport(cfg.Telegram, reportOK, "en", 1, 0); err != nil {
		t.Fatalf("SendTelegramReport ok failed: %v", err)
	}
	if len(captured) != 2 {
		t.Fatalf("captured payloads = %d, want 2", len(captured))
	}
	if captured[0]["chat_id"] != "1001" {
		t.Errorf("chat_id = %v, want 1001", captured[0]["chat_id"])
	}
	if captured[0]["message_thread_id"] != float64(42) {
		t.Errorf("message_thread_id = %v, want 42", captured[0]["message_thread_id"])
	}
	if captured[0]["disable_notification"] != true {
		t.Errorf("disable_notification = %v, want true", captured[0]["disable_notification"])
	}

	// Alert report (90% > 80%) -> silent overridden to false
	captured = nil
	cfg, reportWarn := sampleReport(t, 90)
	cfg.Telegram.APIBase = srv.URL
	if err := SendTelegramReport(cfg.Telegram, reportWarn, "en", 1, 0); err != nil {
		t.Fatalf("SendTelegramReport warn failed: %v", err)
	}
	if len(captured) != 2 || captured[0]["disable_notification"] != false {
		t.Errorf("expected alert to override silent mode, got %+v", captured)
	}
}

func TestTelegramRedactsTokenInError(t *testing.T) {
	cfg, report := sampleReport(t, 10)
	// Use an unreachable local port so the HTTP client error includes the full request URL with bot token
	cfg.Telegram.APIBase = "http://127.0.0.1:1"
	cfg.Telegram.Timeout = 2

	err := SendTelegramReport(cfg.Telegram, report, "en", 1, 0)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	var notifErr *NotificationError
	if !errors.As(err, &notifErr) {
		t.Fatalf("expected *NotificationError, got %T", err)
	}
	if strings.Contains(err.Error(), "SECRET_TOKEN_XYZ") {
		t.Errorf("error leaked bot token: %s", err.Error())
	}
	if !strings.Contains(err.Error(), "***") {
		t.Errorf("expected redacted marker *** in error: %s", err.Error())
	}
}

func TestEmailRetryAndMIMEBuild(t *testing.T) {
	cfg, report := sampleReport(t, 10)
	orig := deliverSMTPFunc
	t.Cleanup(func() { deliverSMTPFunc = orig })

	calls := 0
	var capturedMIME string
	deliverSMTPFunc = func(_ config.EmailConfig, rawMsg []byte) error {
		calls++
		capturedMIME = string(rawMsg)
		if calls == 1 {
			return errors.New("transient error with super-secret-pass")
		}
		return nil
	}

	if err := SendEmailReport(cfg.Email, report, "en", 2, 0); err != nil {
		t.Fatalf("SendEmailReport failed: %v", err)
	}
	if calls != 2 {
		t.Errorf("SMTP delivery calls = %d, want 2", calls)
	}
	if !strings.Contains(capturedMIME, "multipart/alternative") || !strings.Contains(capturedMIME, "text/html") {
		t.Errorf("expected multipart/alternative HTML MIME message")
	}
}

func TestDispatchAnomalyEmailAndTelegram(t *testing.T) {
	cfg, _ := sampleReport(t, 10)
	origSMTP := deliverSMTPFunc
	t.Cleanup(func() { deliverSMTPFunc = origSMTP })

	var smtpPayloads []string
	deliverSMTPFunc = func(_ config.EmailConfig, rawMsg []byte) error {
		smtpPayloads = append(smtpPayloads, string(rawMsg))
		return nil
	}

	var mu sync.Mutex
	var tgPayloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		tgPayloads = append(tgPayloads, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer srv.Close()
	cfg.Telegram.APIBase = srv.URL

	ratio := 7.5
	eval := anomaly.Evaluation{
		ServerName:        "test-node",
		Interfaces:        []string{"eth0"},
		ResetTimezoneName: "UTC",
		ResetTZ:           time.UTC,
		EvaluatedAt:       time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC),
		BillingMode:       "both",
		TrafficUnit:       "GiB",
		UnitDivisor:       gib,
		Granularity:       "5m",
		Window:            15 * time.Minute,
		BaselineHours:     24,
		BaselineSamples:   20,
		BaselineMedian:    1.0,
		EffectiveLimit:    5.0,
		Triggered:         true,
		BaselineTriggered: true,
		Level:             "warning",
		CurrentWindow: anomaly.WindowSample{
			StartUTC:  time.Date(2026, time.December, 7, 14, 0, 0, 0, time.UTC),
			EndUTC:    time.Date(2026, time.December, 7, 14, 15, 0, 0, time.UTC),
			Elapsed:   15 * time.Minute,
			BillBytes: 7500 * 1024 * 1024,
			Billable:  7.5,
			Ratio:     &ratio,
			Anomalous: true,
		},
	}

	// Alert event -> Telegram must override DisableNotification=true to false
	alertEvent := anomaly.AlertEvent{
		Action:        anomaly.ActionAlert,
		Reason:        "new_anomaly",
		Evaluation:    eval,
		IncidentStart: eval.EvaluatedAt,
		PeakTraffic:   7.5,
		AlertCount:    1,
	}
	if err := DispatchAnomalyNotifications(cfg, alertEvent, []string{"email", "telegram"}); err != nil {
		t.Fatalf("DispatchAnomalyNotifications alert: %v", err)
	}
	if len(smtpPayloads) != 1 || !strings.Contains(smtpPayloads[0], "multipart/alternative") {
		t.Errorf("expected 1 HTML SMTP payload, got %d", len(smtpPayloads))
	}
	if len(tgPayloads) != 2 || tgPayloads[0]["disable_notification"] != false {
		t.Errorf("expected audible Telegram alert, got %+v", tgPayloads)
	}

	// Recovery event -> Telegram respects DisableNotification=true
	tgPayloads = nil
	recEvent := anomaly.AlertEvent{
		Action:           anomaly.ActionRecovery,
		Reason:           "recovery",
		Evaluation:       eval,
		IncidentStart:    eval.EvaluatedAt.Add(-30 * time.Minute),
		IncidentDuration: 30 * time.Minute,
		PeakTraffic:      7.5,
		AlertCount:       1,
	}
	if err := DispatchAnomalyNotifications(cfg, recEvent, []string{"telegram"}); err != nil {
		t.Fatalf("DispatchAnomalyNotifications recovery: %v", err)
	}
	if len(tgPayloads) != 2 || tgPayloads[0]["disable_notification"] != true {
		t.Errorf("expected recovery to respect DisableNotification=true, got %+v", tgPayloads)
	}
}

func TestTelegramInteractiveButtonsMenuCallbacksAndPolling(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	var payloads []map[string]any

	// Step 1: Verify SendTelegramReport attaches inline Refresh button when Interactive=true
	srvSend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		methods = append(methods, r.URL.Path)
		payloads = append(payloads, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":10}}`))
	}))
	defer srvSend.Close()

	cfg, report := sampleReport(t, 10)
	cfg.Telegram.APIBase = srvSend.URL
	cfg.Telegram.Interactive = true
	cfg.Telegram.ChatIDs = []string{"1001"}
	if err := SendTelegramReport(cfg.Telegram, report, "zh", 1, 0); err != nil {
		t.Fatalf("SendTelegramReport interactive: %v", err)
	}
	if len(payloads) != 1 || payloads[0]["reply_markup"] == nil {
		t.Fatalf("expected reply_markup attached on interactive Telegram report, got %+v", payloads)
	}
	markupBytes, _ := json.Marshal(payloads[0]["reply_markup"])
	if !strings.Contains(string(markupBytes), "🔄 刷新") || !strings.Contains(string(markupBytes), CallbackRefreshToday) {
		t.Errorf("unexpected inline keyboard markup: %s", string(markupBytes))
	}

	// Step 2: Verify command parsing and chat authorization
	if cmd, ok := ParseTelegramCommand("  /Report@MyVnstatBot extra "); !ok || cmd != "report" {
		t.Errorf("ParseTelegramCommand = (%q, %v), want (report, true)", cmd, ok)
	}
	if _, ok := ParseTelegramCommand("hello world"); ok {
		t.Errorf("expected non-slash message not to parse as command")
	}
	if !IsAuthorizedTelegramChat(1001, "", []string{"1001", "@ops_group"}) {
		t.Errorf("expected numeric chat ID 1001 to be authorized")
	}
	if !IsAuthorizedTelegramChat(-100999, "Ops_Group", []string{"1001", "@ops_group"}) {
		t.Errorf("expected @ops_group username to be authorized case-insensitively")
	}
	if IsAuthorizedTelegramChat(9999, "stranger", []string{"1001", "@ops_group"}) {
		t.Errorf("unexpected authorization for stranger chat")
	}

	// Step 3: End-to-end RunTelegramBot: menu registration + /today command + callback refresh + not-modified + unauthorized
	mu.Lock()
	methods = nil
	payloads = nil
	mu.Unlock()

	pollCount := 0
	editCalls := 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var srvBot *httptest.Server
	srvBot = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)

		mu.Lock()
		methods = append(methods, r.URL.Path)
		payloads = append(payloads, body)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/setMyCommands"):
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/setChatMenuButton"):
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			mu.Lock()
			pollCount++
			curPoll := pollCount
			mu.Unlock()
			switch curPoll {
			case 1:
				_, _ = w.Write([]byte(`{"ok":true,"result":[
					{"update_id":1,"message":{"message_id":20,"chat":{"id":9999,"type":"private"},"text":"/today"}},
					{"update_id":2,"message":{"message_id":21,"chat":{"id":1001,"type":"private"},"text":"/today@MyBot"}},
					{"update_id":3,"callback_query":{"id":"cq-1","message":{"message_id":10,"chat":{"id":1001,"type":"private"}},"data":"tg:refresh:today"}},
					{"update_id":4,"callback_query":{"id":"cq-2","message":{"message_id":11,"chat":{"id":1001,"type":"private"}},"data":"tg:refresh:yesterday"}}
				]}`))
			default:
				cancel()
				_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
			}
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			mu.Lock()
			editCalls++
			ec := editCalls
			mu.Unlock()
			if ec == 2 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: message is not modified"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":10}}`))
		case strings.HasSuffix(r.URL.Path, "/sendMessage"), strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srvBot.Close()

	cfg.Telegram.APIBase = srvBot.URL
	var handledActions []string
	var actionMu sync.Mutex
	handler := func(_ context.Context, action string) (TelegramActionResult, error) {
		actionMu.Lock()
		handledActions = append(handledActions, action)
		actionMu.Unlock()
		return TelegramActionResult{
			HTML:        "<b>Refreshed: " + action + "</b>",
			ReplyMarkup: ReportInlineKeyboard(action, "zh"),
		}, nil
	}

	RunTelegramBot(ctx, cfg.Telegram, "zh", handler)

	actionMu.Lock()
	gotActions := append([]string(nil), handledActions...)
	actionMu.Unlock()
	// Unauthorized chat 9999 must be ignored; authorized updates 2, 3, 4 must run today, today, yesterday
	if len(gotActions) != 3 || gotActions[0] != "today" || gotActions[1] != "today" || gotActions[2] != "yesterday" {
		t.Fatalf("handled actions = %v, want [today today yesterday]", gotActions)
	}

	mu.Lock()
	var sawMenu, sawMenuBtn, sawEdit, sawReplySend, sawNotModToast bool
	for i, m := range methods {
		p := payloads[i]
		switch {
		case strings.HasSuffix(m, "/setMyCommands"):
			sawMenu = true
		case strings.HasSuffix(m, "/setChatMenuButton"):
			sawMenuBtn = true
		case strings.HasSuffix(m, "/editMessageText"):
			sawEdit = true
		case strings.HasSuffix(m, "/sendMessage"):
			if p["chat_id"] == "9999" {
				t.Errorf("unauthorized chat 9999 received a reply!")
			}
			if p["chat_id"] == "1001" && p["reply_markup"] != nil {
				sawReplySend = true
			}
		case strings.HasSuffix(m, "/answerCallbackQuery"):
			if p["callback_query_id"] == "cq-2" && p["text"] == "已是最新数据" {
				sawNotModToast = true
			}
		}
	}
	mu.Unlock()

	if !sawMenu || !sawMenuBtn || !sawEdit || !sawReplySend || !sawNotModToast {
		t.Errorf("missing expected bot API interactions: menu=%v btn=%v edit=%v reply=%v notModToast=%v",
			sawMenu, sawMenuBtn, sawEdit, sawReplySend, sawNotModToast)
	}
}
