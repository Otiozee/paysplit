// Package email delivers transactional mail. The log sender is the development
// default; SMTP targets ZeptoMail (or any compatible relay) in production.
package email

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/mail"
	"net/smtp"
	"strings"

	"paysplit/internal/ids"
)

type Message struct {
	To      string
	Subject string
	Text    string
	HTML    string
}

type Sender interface {
	Name() string
	Send(ctx context.Context, msg Message) error
}

// LogSender writes a redacted line for every message unless explicitly
// configured to include bodies for local development.
type LogSender struct {
	logger      *slog.Logger
	includeBody bool
}

func NewLogSender(logger *slog.Logger, includeBody bool) *LogSender {
	return &LogSender{logger: logger, includeBody: includeBody}
}

func (s *LogSender) Name() string { return "log" }

func (s *LogSender) Send(ctx context.Context, msg Message) error {
	s.logger.InfoContext(ctx, "email (log provider)", slog.String("to", msg.To), slog.String("subject", msg.Subject))
	if s.includeBody {
		s.logger.InfoContext(ctx, "email body (development only)", slog.String("text", msg.Text))
	}
	return nil
}

// SMTPSender delivers through a STARTTLS-capable relay.
type SMTPSender struct {
	host     string
	port     int
	username string
	password string
	from     string
	fromName string
}

func NewSMTPSender(host string, port int, username, password, from, fromName string) (*SMTPSender, error) {
	if host == "" {
		return nil, errors.New("SMTP_HOST is required for the smtp email provider")
	}
	if from == "" {
		return nil, errors.New("EMAIL_FROM is required")
	}
	if _, err := mail.ParseAddress(from); err != nil {
		return nil, fmt.Errorf("invalid EMAIL_FROM: %w", err)
	}
	return &SMTPSender{host: host, port: port, username: username, password: password, from: from, fromName: fromName}, nil
}

func (s *SMTPSender) Name() string { return "smtp" }

func (s *SMTPSender) Send(_ context.Context, msg Message) error {
	to, err := mail.ParseAddress(strings.TrimSpace(msg.To))
	if err != nil {
		return fmt.Errorf("invalid recipient: %w", err)
	}
	subject := strings.NewReplacer("\r", " ", "\n", " ").Replace(msg.Subject)
	fromHeader := s.from
	if s.fromName != "" {
		fromHeader = mime.QEncoding.Encode("utf-8", s.fromName) + " <" + s.from + ">"
	}
	var b strings.Builder
	b.WriteString("From: " + fromHeader + "\r\n")
	b.WriteString("To: " + to.String() + "\r\n")
	b.WriteString("Subject: " + mime.QEncoding.Encode("utf-8", subject) + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	if msg.HTML != "" {
		boundary := ids.Hex(12)
		b.WriteString("Content-Type: multipart/alternative; boundary=\"" + boundary + "\"\r\n\r\n")
		b.WriteString("--" + boundary + "\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + msg.Text + "\r\n")
		b.WriteString("--" + boundary + "\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" + msg.HTML + "\r\n")
		b.WriteString("--" + boundary + "--\r\n")
	} else {
		b.WriteString("Content-Type: text/plain; charset=utf-8\r\n\r\n" + msg.Text + "\r\n")
	}
	addr := fmt.Sprintf("%s:%d", s.host, s.port)
	var auth smtp.Auth
	if s.username != "" {
		auth = smtp.PlainAuth("", s.username, s.password, s.host)
	}
	if err := smtp.SendMail(addr, auth, s.from, []string{to.Address}, []byte(b.String())); err != nil {
		return fmt.Errorf("smtp send: %w", err)
	}
	return nil
}
