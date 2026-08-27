package delivery

import (
	"io"
	"net/http"
	"strings"
	"time"

	"alert-event-router/internal/model"
)

// SMSSender delivers events via an HTTP SMS gateway.
type SMSSender struct {
	Client *http.Client
}

// NewSMSSender returns a new SMS sender.
func NewSMSSender() *SMSSender {
	return &SMSSender{Client: &http.Client{Timeout: 5 * time.Second}}
}

// Channel implements Sender.
func (s *SMSSender) Channel() string { return model.ChannelSMS }

// Target extracts the phone number from config.
func (s *SMSSender) Target(cfg map[string]string) string { return cfg["phone"] }

// Send posts the event to the configured SMS gateway.
func (s *SMSSender) Send(cfg map[string]string, ev *model.Event) Result {
	url := cfg["url"]
	phone := cfg["phone"]
	if url == "" {
		return Result{Success: false, Error: "sms: missing gateway url"}
	}
	if phone == "" {
		return Result{Success: false, Error: "sms: missing phone"}
	}
	body := strings.NewReader("phone=" + phone + "&text=" + ev.Title + ": " + ev.Message)
	resp, err := s.do(url, body)
	if err != nil {
		return Result{Success: false, Error: "sms: " + err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return Result{Success: false, Error: "sms: gateway returned " + resp.Status + " " + string(b)}
	}
	return Result{Success: true}
}

func (s *SMSSender) do(url string, body *strings.Reader) (*http.Response, error) {
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequest(http.MethodPost, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return client.Do(req)
}
