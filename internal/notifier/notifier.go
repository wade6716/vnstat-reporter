// Package notifier implements SMTP Email and Telegram Bot notification channels.
package notifier

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wade6716/vnstat-reporter/internal/analytics"
	"github.com/wade6716/vnstat-reporter/internal/anomaly"
	"github.com/wade6716/vnstat-reporter/internal/config"
	"github.com/wade6716/vnstat-reporter/internal/formatter"
)

// TelegramMaxLen is the maximum character length of a single Telegram text message.
const TelegramMaxLen = 4096

// NotificationError is returned when a notification channel fails after all retries.
type NotificationError struct {
	Message string
	Cause   error
}

func (e *NotificationError) Error() string {
	return e.Message
}

func (e *NotificationError) Unwrap() error {
	return e.Cause
}

// Redact replaces any non-empty secret substrings in text with "***".
func Redact(text string, secrets []string) string {
	masked := text
	for _, secret := range secrets {
		if secret != "" {
			masked = strings.ReplaceAll(masked, secret, "***")
		}
	}
	return masked
}

func withRetry(
	fn func() error,
	retries int,
	delay time.Duration,
	actionName string,
	redactSecrets []string,
) error {
	if retries < 1 {
		retries = 1
	}
	var lastErr error
	for attempt := 1; attempt <= retries; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		lastErr = err
		safeErr := Redact(err.Error(), redactSecrets)
		if attempt < retries {
			slog.Warn(
				fmt.Sprintf("%s failed (attempt %d/%d): %s. Retrying in %.1fs...",
					actionName, attempt, retries, safeErr, delay.Seconds()),
			)
			if delay > 0 {
				time.Sleep(delay)
			}
		} else {
			slog.Error(fmt.Sprintf("%s failed after %d attempts: %s", actionName, retries, safeErr))
		}
	}
	safeFinal := Redact(lastErr.Error(), redactSecrets)
	return &NotificationError{
		Message: fmt.Sprintf("%s failed: %s", actionName, safeFinal),
		Cause:   lastErr,
	}
}

// loginAuth implements the SMTP LOGIN authentication mechanism for servers that do not advertise PLAIN.
type loginAuth struct {
	username string
	password string
}

func (a *loginAuth) Start(_ *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", []byte{}, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
	switch {
	case strings.Contains(prompt, "username"):
		return []byte(a.username), nil
	case strings.Contains(prompt, "password"):
		return []byte(a.password), nil
	default:
		return nil, fmt.Errorf("unexpected SMTP LOGIN prompt: %q", string(fromServer))
	}
}

func chooseSMTPAuth(client *smtp.Client, cfg config.EmailConfig) smtp.Auth {
	if ok, params := client.Extension("AUTH"); ok {
		upper := strings.ToUpper(params)
		if strings.Contains(upper, "PLAIN") {
			return smtp.PlainAuth("", cfg.User, cfg.Password, cfg.Server)
		}
		if strings.Contains(upper, "LOGIN") {
			return &loginAuth{username: cfg.User, password: cfg.Password}
		}
	}
	return smtp.PlainAuth("", cfg.User, cfg.Password, cfg.Server)
}

func writeQuotedPrintable(dst io.Writer, content string) error {
	qp := quotedprintable.NewWriter(dst)
	if _, err := io.WriteString(qp, content); err != nil {
		return err
	}
	return qp.Close()
}

func buildEmailMIME(cfg config.EmailConfig, subject, plainBody, htmlBody string) ([]byte, error) {
	var buf bytes.Buffer
	fromAddr := (&mail.Address{Name: cfg.FromName, Address: cfg.User}).String()
	encodedSubject := mime.QEncoding.Encode("utf-8", subject)

	fmt.Fprintf(&buf, "From: %s\r\n", fromAddr)
	fmt.Fprintf(&buf, "To: %s\r\n", strings.Join(cfg.Receivers, ", "))
	fmt.Fprintf(&buf, "Subject: %s\r\n", encodedSubject)
	fmt.Fprintf(&buf, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	buf.WriteString("MIME-Version: 1.0\r\n")

	if htmlBody == "" {
		buf.WriteString("Content-Type: text/plain; charset=\"utf-8\"\r\n")
		buf.WriteString("Content-Transfer-Encoding: quoted-printable\r\n\r\n")
		if err := writeQuotedPrintable(&buf, plainBody); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}

	mw := multipart.NewWriter(&buf)
	fmt.Fprintf(&buf, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", mw.Boundary())

	plainHeader := textproto.MIMEHeader{
		"Content-Type":              {"text/plain; charset=\"utf-8\""},
		"Content-Transfer-Encoding": {"quoted-printable"},
	}
	plainPart, err := mw.CreatePart(plainHeader)
	if err != nil {
		return nil, err
	}
	if err := writeQuotedPrintable(plainPart, plainBody); err != nil {
		return nil, err
	}

	htmlHeader := textproto.MIMEHeader{
		"Content-Type":              {"text/html; charset=\"utf-8\""},
		"Content-Transfer-Encoding": {"quoted-printable"},
	}
	htmlPart, err := mw.CreatePart(htmlHeader)
	if err != nil {
		return nil, err
	}
	if err := writeQuotedPrintable(htmlPart, htmlBody); err != nil {
		return nil, err
	}

	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// deliverSMTPFunc is the hook used to perform actual SMTP delivery (overridable in tests).
var deliverSMTPFunc = deliverSMTP

func deliverSMTP(cfg config.EmailConfig, rawMsg []byte) error {
	addr := net.JoinHostPort(cfg.Server, fmt.Sprintf("%d", cfg.Port))
	timeout := time.Duration(cfg.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	tlsCfg := &tls.Config{ServerName: cfg.Server, MinVersion: tls.VersionTLS12}

	var client *smtp.Client
	if cfg.Port == 465 {
		dialer := &net.Dialer{Timeout: timeout}
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
		if err != nil {
			return err
		}
		_ = conn.SetDeadline(time.Now().Add(timeout))
		client, err = smtp.NewClient(conn, cfg.Server)
		if err != nil {
			_ = conn.Close()
			return err
		}
	} else {
		conn, err := net.DialTimeout("tcp", addr, timeout)
		if err != nil {
			return err
		}
		_ = conn.SetDeadline(time.Now().Add(timeout))
		client, err = smtp.NewClient(conn, cfg.Server)
		if err != nil {
			_ = conn.Close()
			return err
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			_ = client.Close()
			return err
		}
	}
	defer client.Close()

	auth := chooseSMTPAuth(client, cfg)
	if err := client.Auth(auth); err != nil {
		return err
	}
	if err := client.Mail(cfg.User); err != nil {
		return err
	}
	for _, rcpt := range cfg.Receivers {
		if err := client.Rcpt(rcpt); err != nil {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(rawMsg); err != nil {
		_ = w.Close()
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

// SendEmailReport sends the traffic report via SMTP with SSL/STARTTLS, HTML+plain, and retries.
func SendEmailReport(
	emailCfg config.EmailConfig,
	report analytics.TrafficReport,
	lang string,
	retries int,
	retryDelay time.Duration,
) error {
	subject := formatter.FormatSubject(report, lang)
	plainBody := formatter.FormatPlainText(report, lang)
	htmlBody := ""
	if emailCfg.UseHTML {
		htmlBody = formatter.FormatHTMLEmail(report, lang)
	}

	rawMsg, err := buildEmailMIME(emailCfg, subject, plainBody, htmlBody)
	if err != nil {
		return &NotificationError{Message: fmt.Sprintf("SMTP email build failed: %v", err), Cause: err}
	}

	err = withRetry(
		func() error { return deliverSMTPFunc(emailCfg, rawMsg) },
		retries,
		retryDelay,
		"SMTP email delivery",
		[]string{emailCfg.Password},
	)
	if err != nil {
		return err
	}
	slog.Info(fmt.Sprintf("Email report sent successfully to %d recipient(s).", len(emailCfg.Receivers)))
	return nil
}

func splitLinesKeepEnds(text string) []string {
	if text == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			lines = append(lines, text[start:i+1])
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

// SplitTelegramMessage splits an oversized Telegram message cleanly along line boundaries
// using Unicode rune counts so multi-byte UTF-8 characters are never split mid-rune.
func SplitTelegramMessage(text string, maxLen int) []string {
	if maxLen <= 0 {
		maxLen = TelegramMaxLen
	}
	if utf8.RuneCountInString(text) <= maxLen {
		return []string{text}
	}

	var chunks []string
	var currentLines []string
	currentLen := 0

	for _, line := range splitLinesKeepEnds(text) {
		lineLen := utf8.RuneCountInString(line)
		if lineLen > maxLen {
			if len(currentLines) > 0 {
				chunks = append(chunks, strings.Join(currentLines, ""))
				currentLines = nil
				currentLen = 0
			}
			runes := []rune(line)
			for start := 0; start < len(runes); start += maxLen {
				end := start + maxLen
				if end > len(runes) {
					end = len(runes)
				}
				chunks = append(chunks, string(runes[start:end]))
			}
			continue
		}

		if currentLen+lineLen > maxLen && len(currentLines) > 0 {
			chunks = append(chunks, strings.Join(currentLines, ""))
			currentLines = []string{line}
			currentLen = lineLen
		} else {
			currentLines = append(currentLines, line)
			currentLen += lineLen
		}
	}

	if len(currentLines) > 0 {
		chunks = append(chunks, strings.Join(currentLines, ""))
	}
	return chunks
}

type telegramPayload struct {
	ChatID                string                        `json:"chat_id"`
	Text                  string                        `json:"text"`
	ParseMode             string                        `json:"parse_mode"`
	DisableWebPagePreview bool                          `json:"disable_web_page_preview"`
	DisableNotification   bool                          `json:"disable_notification"`
	MessageThreadID       *int                          `json:"message_thread_id,omitempty"`
	ReplyMarkup           *TelegramInlineKeyboardMarkup `json:"reply_markup,omitempty"`
}

type telegramAPIResponse struct {
	OK          bool   `json:"ok"`
	Description string `json:"description"`
}

func newTelegramHTTPClient(tgCfg config.TelegramConfig) (*http.Client, error) {
	timeout := time.Duration(tgCfg.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if tgCfg.Proxy != "" {
		proxyURL, err := url.Parse(tgCfg.Proxy)
		if err != nil {
			return nil, fmt.Errorf("invalid TELEGRAM_PROXY URL %q: %w", tgCfg.Proxy, err)
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
	}, nil
}

func postTelegramMessage(
	client *http.Client,
	tgCfg config.TelegramConfig,
	chatID string,
	text string,
	disableNotification bool,
) error {
	return postTelegramMessageWithMarkup(client, tgCfg, chatID, tgCfg.TopicID, text, disableNotification, nil)
}

func postTelegramMessageWithMarkup(
	client *http.Client,
	tgCfg config.TelegramConfig,
	chatID string,
	topicID *int,
	text string,
	disableNotification bool,
	replyMarkup *TelegramInlineKeyboardMarkup,
) error {
	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", tgCfg.APIBase, tgCfg.BotToken)
	payload := telegramPayload{
		ChatID:                chatID,
		Text:                  text,
		ParseMode:             "HTML",
		DisableWebPagePreview: true,
		DisableNotification:   disableNotification,
		MessageThreadID:       topicID,
		ReplyMarkup:           replyMarkup,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode >= 400 {
		desc := strings.TrimSpace(string(rawResp))
		var parsed telegramAPIResponse
		if json.Unmarshal(rawResp, &parsed) == nil && parsed.Description != "" {
			desc = parsed.Description
		}
		return &NotificationError{Message: fmt.Sprintf("Telegram HTTP %d: %s", resp.StatusCode, desc)}
	}

	var parsed telegramAPIResponse
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		return fmt.Errorf("invalid Telegram JSON response: %w", err)
	}
	if !parsed.OK {
		desc := parsed.Description
		if desc == "" {
			desc = "Unknown Telegram API error"
		}
		return &NotificationError{Message: fmt.Sprintf("Telegram API error: %s", desc)}
	}
	return nil
}

// SendTelegramReport sends the report to all configured Telegram chat IDs with retries.
func SendTelegramReport(
	tgCfg config.TelegramConfig,
	report analytics.TrafficReport,
	lang string,
	retries int,
	retryDelay time.Duration,
) error {
	client, err := newTelegramHTTPClient(tgCfg)
	if err != nil {
		return &NotificationError{Message: err.Error(), Cause: err}
	}

	messageHTML := formatter.FormatTelegramHTML(report, lang)
	chunks := SplitTelegramMessage(messageHTML, TelegramMaxLen)

	var markup *TelegramInlineKeyboardMarkup
	if tgCfg.Interactive {
		markup = ReportInlineKeyboard(report.ReportMode, lang)
	}

	// Never mute critical/warning alerts even if silent mode is enabled for routine reports
	silent := tgCfg.DisableNotification && report.StatusLevel == "ok"

	for _, chatID := range tgCfg.ChatIDs {
		for idx, chunk := range chunks {
			cid := chatID
			txt := chunk
			var chunkMarkup *TelegramInlineKeyboardMarkup
			if idx == len(chunks)-1 {
				chunkMarkup = markup
			}
			action := fmt.Sprintf("Telegram delivery (chat=%s, part=%d/%d)", cid, idx+1, len(chunks))
			err := withRetry(
				func() error {
					return postTelegramMessageWithMarkup(client, tgCfg, cid, tgCfg.TopicID, txt, silent, chunkMarkup)
				},
				retries,
				retryDelay,
				action,
				[]string{tgCfg.BotToken},
			)
			if err != nil {
				return err
			}
		}
	}

	slog.Info(fmt.Sprintf("Telegram report sent successfully to %d chat(s).", len(tgCfg.ChatIDs)))
	return nil
}

// DispatchNotifications sends the report across all active notification channels, aggregating any failures.
func DispatchNotifications(cfg config.Config, report analytics.TrafficReport, channels []string) error {
	retryDelay := time.Duration(cfg.RetryDelay * float64(time.Second))
	var errs []string
	for _, channel := range channels {
		var err error
		switch channel {
		case "email":
			err = SendEmailReport(cfg.Email, report, cfg.ReportLang, cfg.RetryCount, retryDelay)
		case "telegram":
			err = SendTelegramReport(cfg.Telegram, report, cfg.ReportLang, cfg.RetryCount, retryDelay)
		default:
			err = errors.New("unsupported channel")
		}
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", channel, err))
		}
	}
	if len(errs) > 0 {
		return &NotificationError{Message: strings.Join(errs, "; ")}
	}
	return nil
}

// SendEmailAnomaly sends a traffic anomaly alert or recovery email via SMTP with retries.
func SendEmailAnomaly(
	emailCfg config.EmailConfig,
	event anomaly.AlertEvent,
	lang string,
	retries int,
	retryDelay time.Duration,
) error {
	subject := formatter.FormatAnomalySubject(event, lang)
	plainBody := formatter.FormatAnomalyPlainText(event, lang)
	htmlBody := ""
	if emailCfg.UseHTML {
		htmlBody = formatter.FormatAnomalyHTMLEmail(event, lang)
	}

	rawMsg, err := buildEmailMIME(emailCfg, subject, plainBody, htmlBody)
	if err != nil {
		return &NotificationError{Message: fmt.Sprintf("SMTP anomaly email build failed: %v", err), Cause: err}
	}

	actionName := "SMTP anomaly email delivery"
	if event.Action == anomaly.ActionRecovery {
		actionName = "SMTP recovery email delivery"
	}

	err = withRetry(
		func() error { return deliverSMTPFunc(emailCfg, rawMsg) },
		retries,
		retryDelay,
		actionName,
		[]string{emailCfg.Password},
	)
	if err != nil {
		return err
	}
	slog.Info(fmt.Sprintf("Anomaly %s email sent successfully to %d recipient(s).", event.Action, len(emailCfg.Receivers)))
	return nil
}

// SendTelegramAnomaly sends a traffic anomaly alert or recovery message to configured Telegram chats.
func SendTelegramAnomaly(
	tgCfg config.TelegramConfig,
	event anomaly.AlertEvent,
	lang string,
	retries int,
	retryDelay time.Duration,
) error {
	client, err := newTelegramHTTPClient(tgCfg)
	if err != nil {
		return &NotificationError{Message: err.Error(), Cause: err}
	}

	messageHTML := formatter.FormatAnomalyTelegramHTML(event, lang)
	chunks := SplitTelegramMessage(messageHTML, TelegramMaxLen)

	var markup *TelegramInlineKeyboardMarkup
	if tgCfg.Interactive {
		markup = AnomalyInlineKeyboard(lang)
	}

	// Anomaly alerts always notify audibly; recovery respects TELEGRAM_DISABLE_NOTIFICATION.
	silent := tgCfg.DisableNotification && event.Action == anomaly.ActionRecovery

	for _, chatID := range tgCfg.ChatIDs {
		for idx, chunk := range chunks {
			cid := chatID
			txt := chunk
			var chunkMarkup *TelegramInlineKeyboardMarkup
			if idx == len(chunks)-1 {
				chunkMarkup = markup
			}
			action := fmt.Sprintf("Telegram anomaly delivery (chat=%s, part=%d/%d)", cid, idx+1, len(chunks))
			err := withRetry(
				func() error {
					return postTelegramMessageWithMarkup(client, tgCfg, cid, tgCfg.TopicID, txt, silent, chunkMarkup)
				},
				retries,
				retryDelay,
				action,
				[]string{tgCfg.BotToken},
			)
			if err != nil {
				return err
			}
		}
	}

	slog.Info(fmt.Sprintf("Anomaly %s Telegram message sent successfully to %d chat(s).", event.Action, len(tgCfg.ChatIDs)))
	return nil
}

// DispatchAnomalyNotifications sends an anomaly alert or recovery notification across active channels.
func DispatchAnomalyNotifications(cfg config.Config, event anomaly.AlertEvent, channels []string) error {
	retryDelay := time.Duration(cfg.RetryDelay * float64(time.Second))
	var errs []string
	for _, channel := range channels {
		var err error
		switch channel {
		case "email":
			err = SendEmailAnomaly(cfg.Email, event, cfg.ReportLang, cfg.RetryCount, retryDelay)
		case "telegram":
			err = SendTelegramAnomaly(cfg.Telegram, event, cfg.ReportLang, cfg.RetryCount, retryDelay)
		default:
			err = errors.New("unsupported channel")
		}
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", channel, err))
		}
	}
	if len(errs) > 0 {
		return &NotificationError{Message: strings.Join(errs, "; ")}
	}
	return nil
}
