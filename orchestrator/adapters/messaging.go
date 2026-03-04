package adapters

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// ─── WhatsApp Cloud API ───────────────────────────────────────────────────────

type WhatsAppAdapter struct {
	sharedPhoneID string
	sharedToken   string
	appSecret     string
	client        *http.Client
}

func NewWhatsAppAdapter(phoneID, token, appSecret string) *WhatsAppAdapter {
	return &WhatsAppAdapter{
		sharedPhoneID: phoneID,
		sharedToken:   token,
		appSecret:     appSecret,
		client:        &http.Client{Timeout: 15 * time.Second},
	}
}

// SendTemplate sends a Meta-approved HSM template message.
// phoneID and token are optional — if empty, uses shared credentials.
func (a *WhatsAppAdapter) SendTemplate(
	ctx context.Context,
	to, templateName string,
	params map[string]string,
	phoneID, token string,
) (string, error) {
	if phoneID == "" {
		phoneID = a.sharedPhoneID
	}
	if token == "" {
		token = a.sharedToken
	}

	// Build template components
	var components []map[string]any
	if len(params) > 0 {
		paramList := make([]map[string]any, 0, len(params))
		// Ordered keys for positional params
		for _, v := range params {
			if strings.HasPrefix(v, "_") {
				continue
			}
			paramList = append(paramList, map[string]any{"type": "text", "text": v})
		}
		if len(paramList) > 0 {
			components = append(components, map[string]any{
				"type":       "body",
				"parameters": paramList,
			})
		}
	}

	payload := map[string]any{
		"messaging_product": "whatsapp",
		"to":                to,
		"type":              "template",
		"template": map[string]any{
			"name":       templateName,
			"language":   map[string]string{"code": "en"},
			"components": components,
		},
	}

	body, _ := json.Marshal(payload)
	url := fmt.Sprintf("https://graph.facebook.com/v19.0/%s/messages", phoneID)

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("whatsapp send: %w", err)
	}
	defer resp.Body.Close()

	var result struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
		Error *struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		} `json:"error"`
	}
	json.NewDecoder(resp.Body).Decode(&result)

	if result.Error != nil {
		return "", fmt.Errorf("whatsapp API %d: %s", result.Error.Code, result.Error.Message)
	}
	if len(result.Messages) > 0 {
		return result.Messages[0].ID, nil
	}
	return "", nil
}

// VerifyWebhook validates X-Hub-Signature-256 header.
func (a *WhatsAppAdapter) VerifyWebhook(payload []byte, signature, secret string) error {
	if secret == "" {
		secret = a.appSecret
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(expected), []byte(signature)) {
		return fmt.Errorf("whatsapp: invalid webhook signature")
	}
	return nil
}

// ─── Telegram Bot API ─────────────────────────────────────────────────────────

type TelegramAdapter struct {
	botToken string
	client   *http.Client
}

func NewTelegramAdapter(botToken string) *TelegramAdapter {
	return &TelegramAdapter{
		botToken: botToken,
		client:   &http.Client{Timeout: 10 * time.Second},
	}
}

func (a *TelegramAdapter) SendMessage(
	ctx context.Context,
	chatID, text string,
	buttons [][]map[string]string,
) (int, error) {
	payload := map[string]any{
		"chat_id":    chatID,
		"text":       text,
		"parse_mode": "MarkdownV2",
	}

	if len(buttons) > 0 {
		keyboard := make([][][]map[string]string, len(buttons))
		for i, row := range buttons {
			keyboard[i] = [][]map[string]string{row}
		}
		payload["reply_markup"] = map[string]any{"inline_keyboard": buttons}
	}

	body, _ := json.Marshal(payload)
	url := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage", a.botToken)

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("telegram send: %w", err)
	}
	defer resp.Body.Close()

	var result struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	json.NewDecoder(resp.Body).Decode(&result)

	if !result.OK {
		return 0, fmt.Errorf("telegram: %s", result.Description)
	}
	return result.Result.MessageID, nil
}

func (a *TelegramAdapter) AnswerCallback(ctx context.Context, callbackID string) error {
	payload := map[string]string{"callback_query_id": callbackID}
	body, _ := json.Marshal(payload)

	url := fmt.Sprintf("https://api.telegram.org/bot%s/answerCallbackQuery", a.botToken)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// SetWebhook registers the bot webhook URL with Telegram.
func (a *TelegramAdapter) SetWebhook(ctx context.Context, webhookURL string) error {
	payload := map[string]any{
		"url":             webhookURL,
		"allowed_updates": []string{"message", "callback_query"},
	}
	body, _ := json.Marshal(payload)

	url := fmt.Sprintf("https://api.telegram.org/bot%s/setWebhook", a.botToken)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}
