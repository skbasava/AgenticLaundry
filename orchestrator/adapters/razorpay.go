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
	"time"
)

type RazorpayAdapter struct {
	keyID         string
	keySecret     string
	webhookSecret string
	client        *http.Client
}

func NewRazorpayAdapter(keyID, keySecret, webhookSecret string) *RazorpayAdapter {
	return &RazorpayAdapter{
		keyID:         keyID,
		keySecret:     keySecret,
		webhookSecret: webhookSecret,
		client:        &http.Client{Timeout: 15 * time.Second},
	}
}

func (a *RazorpayAdapter) CreateOrder(ctx context.Context, ref string, amount float64) (map[string]any, error) {
	payload := map[string]any{
		"amount":   int(amount * 100), // Razorpay uses paise
		"currency": "INR",
		"receipt":  ref,
	}
	body, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, "POST",
		"https://api.razorpay.com/v1/orders", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(a.keyID, a.keySecret)
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("razorpay create order: %w", err)
	}
	defer resp.Body.Close()

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("razorpay error: %v", result["error"])
	}
	return result, nil
}

// VerifyWebhook validates the HMAC-SHA256 signature on incoming webhooks.
// Razorpay header: X-Razorpay-Signature: <hex>
func (a *RazorpayAdapter) VerifyWebhook(payload, signature []byte, secret string) error {
	if secret == "" {
		secret = a.webhookSecret
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	expected := hex.EncodeToString(mac.Sum(nil))

	if !hmac.Equal([]byte(expected), signature) {
		return fmt.Errorf("razorpay: invalid webhook signature")
	}
	return nil
}

func (a *RazorpayAdapter) CreateRefund(ctx context.Context, paymentID string, amount float64) (string, error) {
	payload := map[string]any{
		"amount": int(amount * 100),
		"speed":  "normal",
	}
	body, _ := json.Marshal(payload)

	req, err := http.NewRequestWithContext(ctx, "POST",
		fmt.Sprintf("https://api.razorpay.com/v1/payments/%s/refund", paymentID),
		bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(a.keyID, a.keySecret)
	req.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("razorpay refund: %w", err)
	}
	defer resp.Body.Close()

	var result map[string]any
	json.NewDecoder(resp.Body).Decode(&result)
	id, _ := result["id"].(string)
	return id, nil
}
