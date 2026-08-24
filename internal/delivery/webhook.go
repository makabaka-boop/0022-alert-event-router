package delivery

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"alert-event-router/internal/model"
)

// WebhookSender delivers events via an HTTP POST webhook.
type WebhookSender struct {
	Client *http.Client
}

// NewWebhookSender returns a new webhook sender.
func NewWebhookSender() *WebhookSender {
	return &WebhookSender{Client: &http.Client{Timeout: 5 * time.Second}}
}

// Channel implements Sender.
func (w *WebhookSender) Channel() string { return model.ChannelWebhook }

// Target extracts the webhook URL from config.
func (w *WebhookSender) Target(cfg map[string]string) string { return cfg["url"] }

// Send posts the event as JSON to the webhook URL.
func (w *WebhookSender) Send(cfg map[string]string, ev *model.Event) (result Result) {
	url := cfg["url"]
	if url == "" {
		return Result{Success: false, Error: "webhook: missing url"}
	}
	payload, _ := json.Marshal(map[string]any{
		"id":          ev.ID,
		"event_key":   ev.EventKey,
		"source":      ev.Source,
		"level":       ev.Level,
		"title":       ev.Title,
		"message":     ev.Message,
		"occurred_at": ev.OccurredAt,
		"tags":        ev.Tags,
	})
	client := w.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := client.Post(url, "application/json", bytes.NewReader(payload))
	if err != nil {
		return Result{Success: false, Error: "webhook: " + err.Error()}
	}
	defer func() {
		_ = resp.Body.Close()
		result = Result{Success: true}
	}()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return Result{Success: false, Error: "webhook: received " + resp.Status + " " + string(b)}
	}
	return Result{Success: true}
}
