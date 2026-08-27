package delivery

import (
	"net/smtp"

	"alert-event-router/internal/model"
)

// EmailSender delivers events via SMTP.
type EmailSender struct{}

// NewEmailSender returns an SMTP-backed email sender.
func NewEmailSender() *EmailSender { return &EmailSender{} }

// Channel implements Sender.
func (e *EmailSender) Channel() string { return model.ChannelEmail }

// Target extracts the recipient from config.
func (e *EmailSender) Target(cfg map[string]string) string { return cfg["to"] }

// Send delivers the event by email.
func (e *EmailSender) Send(cfg map[string]string, ev *model.Event) Result {
	to := cfg["to"]
	if to == "" {
		return Result{Success: false, Error: "email: missing recipient"}
	}
	from := cfg["from"]
	if from == "" {
		from = "alert@localhost"
	}
	host := cfg["host"]
	if host == "" {
		return Result{Success: false, Error: "email: missing smtp host"}
	}
	msg := []byte("From: " + from + "\r\n" +
		"To: " + to + "\r\n" +
		"Subject: [" + ev.Level + "] " + ev.Title + "\r\n\r\n" +
		ev.Message)
	err := smtp.SendMail(host, nil, from, []string{to}, msg)
	if err != nil {
		return Result{Success: false, Error: "email: " + err.Error()}
	}
	return Result{Success: true}
}
