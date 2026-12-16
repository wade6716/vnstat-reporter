package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/wade6716/vnstat-reporter/internal/config"
)

const (
	// Callback data identifiers for Telegram inline keyboard buttons.
	CallbackRefreshDefault   = "tg:refresh:default"
	CallbackRefreshToday     = "tg:refresh:today"
	CallbackRefreshYesterday = "tg:refresh:yesterday"
	CallbackRefreshPrevCycle = "tg:refresh:prev"
	CallbackRefreshAnomaly   = "tg:refresh:anomaly"

	// Logical actions passed to TelegramActionHandler.
	BotActionReport    = "report"
	BotActionToday     = "today"
	BotActionYesterday = "yesterday"
	BotActionPrevCycle = "prev"
	BotActionAnomaly   = "anomaly"
	BotActionHelp      = "help"
)

// TelegramInlineKeyboardButton represents one button in a Telegram inline keyboard row.
type TelegramInlineKeyboardButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data,omitempty"`
}

// TelegramInlineKeyboardMarkup represents the inline keyboard attached to a Telegram message.
type TelegramInlineKeyboardMarkup struct {
	InlineKeyboard [][]TelegramInlineKeyboardButton `json:"inline_keyboard"`
}

// TelegramBotCommand represents one entry in Telegram's left-side command popup menu.
type TelegramBotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

// TelegramActionResult holds the formatted HTML and optional inline keyboard returned by a bot action.
type TelegramActionResult struct {
	HTML        string
	ReplyMarkup *TelegramInlineKeyboardMarkup
	ToastText   string
}

// TelegramActionHandler computes a fresh Telegram view for a given bot action.
type TelegramActionHandler func(ctx context.Context, action string) (TelegramActionResult, error)

// TelegramChat models the chat object returned inside Telegram updates.
type TelegramChat struct {
	ID       int64  `json:"id"`
	Type     string `json:"type"`
	Username string `json:"username"`
}

// TelegramMessage models an incoming Telegram message or callback origin message.
type TelegramMessage struct {
	MessageID       int64        `json:"message_id"`
	MessageThreadID *int         `json:"message_thread_id,omitempty"`
	Chat            TelegramChat `json:"chat"`
	Text            string       `json:"text"`
}

// TelegramCallbackQuery models an inline button click update from Telegram.
type TelegramCallbackQuery struct {
	ID      string           `json:"id"`
	Message *TelegramMessage `json:"message,omitempty"`
	Data    string           `json:"data"`
}

// TelegramUpdate models a single update returned by Telegram getUpdates.
type TelegramUpdate struct {
	UpdateID      int64                  `json:"update_id"`
	Message       *TelegramMessage       `json:"message,omitempty"`
	CallbackQuery *TelegramCallbackQuery `json:"callback_query,omitempty"`
}

type telegramAPIEnvelope struct {
	OK          bool            `json:"ok"`
	ErrorCode   int             `json:"error_code,omitempty"`
	Description string          `json:"description,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
}

type telegramAPIError struct {
	HTTPStatus  int
	ErrorCode   int
	Description string
}

func (e *telegramAPIError) Error() string {
	code := e.ErrorCode
	if code == 0 {
		code = e.HTTPStatus
	}
	if code > 0 {
		return fmt.Sprintf("Telegram API %d: %s", code, e.Description)
	}
	return fmt.Sprintf("Telegram API error: %s", e.Description)
}

// ReportInlineKeyboard builds an inline keyboard with a Refresh button (and quick live view button when applicable).
func ReportInlineKeyboard(reportMode string, lang string) *TelegramInlineKeyboardMarkup {
	refreshLabel := "🔄 刷新"
	todayLabel := "📊 今日实时"
	anomalyLabel := "🔍 异常检测"
	if lang == "en" {
		refreshLabel = "🔄 Refresh"
		todayLabel = "📊 Today Live"
		anomalyLabel = "🔍 Anomaly"
	}

	switch reportMode {
	case "yesterday":
		return &TelegramInlineKeyboardMarkup{
			InlineKeyboard: [][]TelegramInlineKeyboardButton{
				{
					{Text: refreshLabel, CallbackData: CallbackRefreshYesterday},
					{Text: todayLabel, CallbackData: CallbackRefreshToday},
				},
			},
		}
	case "prev_cycle":
		return &TelegramInlineKeyboardMarkup{
			InlineKeyboard: [][]TelegramInlineKeyboardButton{
				{
					{Text: refreshLabel, CallbackData: CallbackRefreshPrevCycle},
					{Text: todayLabel, CallbackData: CallbackRefreshToday},
				},
			},
		}
	default:
		return &TelegramInlineKeyboardMarkup{
			InlineKeyboard: [][]TelegramInlineKeyboardButton{
				{
					{Text: refreshLabel, CallbackData: CallbackRefreshToday},
					{Text: anomalyLabel, CallbackData: CallbackRefreshAnomaly},
				},
			},
		}
	}
}

// AnomalyInlineKeyboard builds an inline keyboard for anomaly alerts and diagnostics.
func AnomalyInlineKeyboard(lang string) *TelegramInlineKeyboardMarkup {
	refreshLabel := "🔄 刷新检测"
	reportLabel := "📊 今日流量"
	if lang == "en" {
		refreshLabel = "🔄 Refresh Check"
		reportLabel = "📊 Today Traffic"
	}
	return &TelegramInlineKeyboardMarkup{
		InlineKeyboard: [][]TelegramInlineKeyboardButton{
			{
				{Text: refreshLabel, CallbackData: CallbackRefreshAnomaly},
				{Text: reportLabel, CallbackData: CallbackRefreshToday},
			},
		},
	}
}

// DefaultBotCommands returns the command list registered in Telegram's left-side popup menu.
func DefaultBotCommands(lang string) []TelegramBotCommand {
	if lang == "en" {
		return []TelegramBotCommand{
			{Command: "report", Description: "Get latest traffic report"},
			{Command: "today", Description: "View today's real-time traffic"},
			{Command: "yesterday", Description: "View yesterday's complete traffic"},
			{Command: "prev", Description: "View previous billing cycle closing summary"},
			{Command: "anomaly", Description: "Run real-time anomaly detection"},
			{Command: "help", Description: "Show available commands"},
		}
	}
	return []TelegramBotCommand{
		{Command: "report", Description: "获取最新流量报告"},
		{Command: "today", Description: "查看今日实时流量"},
		{Command: "yesterday", Description: "查看昨日完整流量"},
		{Command: "prev", Description: "查看上一计费周期结单"},
		{Command: "anomaly", Description: "执行实时异常流量检测"},
		{Command: "help", Description: "查看可用指令说明"},
	}
}

// IsAuthorizedTelegramChat checks whether an incoming chat matches configured TELEGRAM_CHAT_ID allowlist.
func IsAuthorizedTelegramChat(chatID int64, chatUsername string, allowed []string) bool {
	if len(allowed) == 0 {
		return false
	}
	idStr := strconv.FormatInt(chatID, 10)
	unameLower := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(chatUsername), "@"))
	for _, entry := range allowed {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if trimmed == idStr {
			return true
		}
		if strings.HasPrefix(trimmed, "@") && unameLower != "" {
			if strings.ToLower(strings.TrimPrefix(trimmed, "@")) == unameLower {
				return true
			}
		}
	}
	return false
}

// ParseTelegramCommand extracts the normalized bot command (without leading '/' or '@botname').
func ParseTelegramCommand(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", false
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return "", false
	}
	token := strings.TrimPrefix(fields[0], "/")
	if idx := strings.IndexByte(token, '@'); idx >= 0 {
		token = token[:idx]
	}
	token = strings.ToLower(strings.TrimSpace(token))
	if token == "" {
		return "", false
	}
	return token, true
}

func callTelegramAPI(
	ctx context.Context,
	client *http.Client,
	tgCfg config.TelegramConfig,
	method string,
	payload any,
	resultOut any,
) error {
	endpoint := fmt.Sprintf("%s/bot%s/%s", tgCfg.APIBase, tgCfg.BotToken, method)
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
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

	var parsed telegramAPIEnvelope
	if err := json.Unmarshal(rawResp, &parsed); err != nil {
		if resp.StatusCode >= 400 {
			return &telegramAPIError{HTTPStatus: resp.StatusCode, Description: strings.TrimSpace(string(rawResp))}
		}
		return fmt.Errorf("invalid Telegram JSON response for %s: %w", method, err)
	}

	if resp.StatusCode >= 400 || !parsed.OK {
		desc := parsed.Description
		if desc == "" {
			desc = strings.TrimSpace(string(rawResp))
		}
		if desc == "" {
			desc = "Unknown Telegram API error"
		}
		return &telegramAPIError{
			HTTPStatus:  resp.StatusCode,
			ErrorCode:   parsed.ErrorCode,
			Description: desc,
		}
	}

	if resultOut != nil && len(parsed.Result) > 0 && !bytes.Equal(bytes.TrimSpace(parsed.Result), []byte("null")) {
		if err := json.Unmarshal(parsed.Result, resultOut); err != nil {
			return fmt.Errorf("failed to decode Telegram %s result: %w", method, err)
		}
	}
	return nil
}

// RegisterTelegramBotMenu registers the command list (setMyCommands) and ensures the left-side
// command menu button (setChatMenuButton) is enabled.
func RegisterTelegramBotMenu(
	ctx context.Context,
	client *http.Client,
	tgCfg config.TelegramConfig,
	lang string,
) error {
	cmds := DefaultBotCommands(lang)
	if err := callTelegramAPI(ctx, client, tgCfg, "setMyCommands", map[string]any{
		"commands": cmds,
	}, nil); err != nil {
		return err
	}

	if err := callTelegramAPI(ctx, client, tgCfg, "setChatMenuButton", map[string]any{
		"menu_button": map[string]string{
			"type": "commands",
		},
	}, nil); err != nil {
		return err
	}
	return nil
}

func answerCallbackQuery(
	ctx context.Context,
	client *http.Client,
	tgCfg config.TelegramConfig,
	callbackID string,
	text string,
	showAlert bool,
) error {
	payload := map[string]any{
		"callback_query_id": callbackID,
	}
	if text != "" {
		payload["text"] = text
	}
	if showAlert {
		payload["show_alert"] = true
	}
	return callTelegramAPI(ctx, client, tgCfg, "answerCallbackQuery", payload, nil)
}

func editTelegramMessageText(
	ctx context.Context,
	client *http.Client,
	tgCfg config.TelegramConfig,
	chatID string,
	messageID int64,
	text string,
	markup *TelegramInlineKeyboardMarkup,
) (modified bool, err error) {
	payload := map[string]any{
		"chat_id":                  chatID,
		"message_id":               messageID,
		"text":                     text,
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if markup != nil {
		payload["reply_markup"] = markup
	}

	err = callTelegramAPI(ctx, client, tgCfg, "editMessageText", payload, nil)
	if err != nil {
		var apiErr *telegramAPIError
		if errors.As(err, &apiErr) && strings.Contains(strings.ToLower(apiErr.Description), "message is not modified") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func callbackDataToAction(data string) (string, bool) {
	switch data {
	case CallbackRefreshDefault:
		return BotActionReport, true
	case CallbackRefreshToday:
		return BotActionToday, true
	case CallbackRefreshYesterday:
		return BotActionYesterday, true
	case CallbackRefreshPrevCycle:
		return BotActionPrevCycle, true
	case CallbackRefreshAnomaly:
		return BotActionAnomaly, true
	default:
		return "", false
	}
}

func commandToAction(cmd string, chatType string) (string, bool) {
	switch cmd {
	case "report":
		return BotActionReport, true
	case "today":
		return BotActionToday, true
	case "yesterday":
		return BotActionYesterday, true
	case "prev", "prevcycle", "prev_cycle":
		return BotActionPrevCycle, true
	case "anomaly":
		return BotActionAnomaly, true
	case "help", "start":
		return BotActionHelp, true
	default:
		if chatType == "private" {
			return BotActionHelp, true
		}
		return "", false
	}
}

func resolveReplyTopicID(msg *TelegramMessage, tgCfg config.TelegramConfig) *int {
	if msg == nil {
		return nil
	}
	if msg.MessageThreadID != nil {
		return msg.MessageThreadID
	}
	if msg.Chat.Type == "supergroup" {
		return tgCfg.TopicID
	}
	return nil
}

// HandleTelegramUpdate processes a single incoming Telegram message command or inline button click.
func HandleTelegramUpdate(
	ctx context.Context,
	client *http.Client,
	tgCfg config.TelegramConfig,
	lang string,
	upd TelegramUpdate,
	handler TelegramActionHandler,
) {
	if handler == nil {
		return
	}

	if upd.CallbackQuery != nil {
		cq := upd.CallbackQuery
		if cq.Message == nil {
			_ = answerCallbackQuery(ctx, client, tgCfg, cq.ID, "", false)
			return
		}
		if !IsAuthorizedTelegramChat(cq.Message.Chat.ID, cq.Message.Chat.Username, tgCfg.ChatIDs) {
			msg := "未授权会话"
			if lang == "en" {
				msg = "Unauthorized chat"
			}
			_ = answerCallbackQuery(ctx, client, tgCfg, cq.ID, msg, true)
			return
		}

		action, ok := callbackDataToAction(cq.Data)
		if !ok {
			_ = answerCallbackQuery(ctx, client, tgCfg, cq.ID, "", false)
			return
		}

		res, err := handler(ctx, action)
		if err != nil {
			safeErr := Redact(err.Error(), []string{tgCfg.BotToken})
			slog.Warn(fmt.Sprintf("Telegram callback %q failed: %s", action, safeErr))
			toast := "刷新失败，请查看服务端日志"
			if lang == "en" {
				toast = "Refresh failed; check server logs"
			}
			_ = answerCallbackQuery(ctx, client, tgCfg, cq.ID, toast, true)
			return
		}

		chatIDStr := strconv.FormatInt(cq.Message.Chat.ID, 10)
		chunks := SplitTelegramMessage(res.HTML, TelegramMaxLen)
		if len(chunks) == 1 {
			modified, err := editTelegramMessageText(ctx, client, tgCfg, chatIDStr, cq.Message.MessageID, chunks[0], res.ReplyMarkup)
			if err != nil {
				safeErr := Redact(err.Error(), []string{tgCfg.BotToken})
				slog.Warn(fmt.Sprintf("Telegram editMessageText failed: %s", safeErr))
				toast := "更新消息失败"
				if lang == "en" {
					toast = "Failed to update message"
				}
				_ = answerCallbackQuery(ctx, client, tgCfg, cq.ID, toast, true)
				return
			}
			toast := res.ToastText
			if toast == "" {
				if modified {
					toast = "已刷新"
					if lang == "en" {
						toast = "Refreshed"
					}
				} else {
					toast = "已是最新数据"
					if lang == "en" {
						toast = "Already up to date"
					}
				}
			}
			_ = answerCallbackQuery(ctx, client, tgCfg, cq.ID, toast, false)
			return
		}

		topicID := resolveReplyTopicID(cq.Message, tgCfg)
		for idx, chunk := range chunks {
			var markup *TelegramInlineKeyboardMarkup
			if idx == len(chunks)-1 {
				markup = res.ReplyMarkup
			}
			if err := postTelegramMessageWithMarkup(client, tgCfg, chatIDStr, topicID, chunk, false, markup); err != nil {
				safeErr := Redact(err.Error(), []string{tgCfg.BotToken})
				slog.Warn(fmt.Sprintf("Telegram callback chunk send failed: %s", safeErr))
				break
			}
		}
		toast := "已发送最新报告"
		if lang == "en" {
			toast = "Sent latest report"
		}
		_ = answerCallbackQuery(ctx, client, tgCfg, cq.ID, toast, false)
		return
	}

	if upd.Message == nil {
		return
	}
	msg := upd.Message
	cmd, ok := ParseTelegramCommand(msg.Text)
	if !ok {
		return
	}
	if !IsAuthorizedTelegramChat(msg.Chat.ID, msg.Chat.Username, tgCfg.ChatIDs) {
		slog.Debug(fmt.Sprintf("Ignored Telegram command /%s from unauthorized chat %d", cmd, msg.Chat.ID))
		return
	}

	action, ok := commandToAction(cmd, msg.Chat.Type)
	if !ok {
		return
	}

	chatIDStr := strconv.FormatInt(msg.Chat.ID, 10)
	topicID := resolveReplyTopicID(msg, tgCfg)

	res, err := handler(ctx, action)
	if err != nil {
		safeErr := Redact(err.Error(), []string{tgCfg.BotToken})
		slog.Warn(fmt.Sprintf("Telegram command /%s failed: %s", cmd, safeErr))
		errMsg := fmt.Sprintf("❌ 执行 /%s 失败：%s", cmd, safeErr)
		if lang == "en" {
			errMsg = fmt.Sprintf("❌ Failed to run /%s: %s", cmd, safeErr)
		}
		_ = postTelegramMessageWithMarkup(client, tgCfg, chatIDStr, topicID, errMsg, false, nil)
		return
	}

	chunks := SplitTelegramMessage(res.HTML, TelegramMaxLen)
	for idx, chunk := range chunks {
		var markup *TelegramInlineKeyboardMarkup
		if idx == len(chunks)-1 {
			markup = res.ReplyMarkup
		}
		if err := postTelegramMessageWithMarkup(client, tgCfg, chatIDStr, topicID, chunk, false, markup); err != nil {
			safeErr := Redact(err.Error(), []string{tgCfg.BotToken})
			slog.Warn(fmt.Sprintf("Telegram command reply failed (chat=%s): %s", chatIDStr, safeErr))
			return
		}
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// RunTelegramBot registers the bot's command menu and runs a long-polling getUpdates loop
// until ctx is cancelled.
func RunTelegramBot(
	ctx context.Context,
	tgCfg config.TelegramConfig,
	lang string,
	handler TelegramActionHandler,
) {
	pollCfg := tgCfg
	if pollCfg.Timeout < 35 {
		pollCfg.Timeout = 35
	}
	client, err := newTelegramHTTPClient(pollCfg)
	if err != nil {
		slog.Error(fmt.Sprintf("Failed to initialize Telegram bot HTTP client: %s", Redact(err.Error(), []string{tgCfg.BotToken})))
		return
	}

	menuRegistered := false
	if err := RegisterTelegramBotMenu(ctx, client, tgCfg, lang); err != nil {
		slog.Warn(fmt.Sprintf("Failed to register Telegram command menu on startup (will retry): %s", Redact(err.Error(), []string{tgCfg.BotToken})))
	} else {
		menuRegistered = true
	}

	slog.Info(fmt.Sprintf("Telegram interactive bot started (menu_registered=%t, authorized_chats=%d).", menuRegistered, len(tgCfg.ChatIDs)))

	var offset int64
	var lastWarnAt time.Time

	for ctx.Err() == nil {
		var updates []TelegramUpdate
		err := callTelegramAPI(ctx, client, tgCfg, "getUpdates", map[string]any{
			"offset":          offset,
			"limit":           50,
			"timeout":         25,
			"allowed_updates": []string{"message", "callback_query"},
		}, &updates)

		if err != nil {
			if ctx.Err() != nil {
				break
			}
			safeErr := Redact(err.Error(), []string{tgCfg.BotToken})
			backoff := 5 * time.Second
			var apiErr *telegramAPIError
			if errors.As(err, &apiErr) && (apiErr.ErrorCode == 409 || apiErr.HTTPStatus == 409) {
				backoff = 15 * time.Second
				if time.Since(lastWarnAt) > time.Minute {
					slog.Warn("Telegram getUpdates conflict (409): another instance is polling the same bot token; set TELEGRAM_INTERACTIVE=false on secondary hosts.")
					lastWarnAt = time.Now()
				}
			} else if time.Since(lastWarnAt) > 30*time.Second {
				slog.Warn(fmt.Sprintf("Telegram getUpdates error: %s", safeErr))
				lastWarnAt = time.Now()
			}
			if !sleepWithContext(ctx, backoff) {
				break
			}
			continue
		}

		if !menuRegistered {
			if err := RegisterTelegramBotMenu(ctx, client, tgCfg, lang); err == nil {
				menuRegistered = true
				slog.Info("Telegram command menu registered.")
			}
		}

		for _, upd := range updates {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			HandleTelegramUpdate(ctx, client, tgCfg, lang, upd, handler)
		}
	}

	slog.Info("Telegram interactive bot stopped.")
}
