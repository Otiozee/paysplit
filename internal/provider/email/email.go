// Package email delivers transactional mail. The log sender is the development
// default; SMTP targets ZeptoMail (or any compatible relay) in production.
package email

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"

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
	host        string
	port        int
	username    string
	password    string
	from        string
	fromAddress string
	fromName    string
}

func NewSMTPSender(host string, port int, username, password, from, fromName string) (*SMTPSender, error) {
	if host == "" {
		return nil, errors.New("SMTP_HOST is required for the smtp email provider")
	}
	if from == "" {
		return nil, errors.New("EMAIL_FROM is required")
	}
	fromParsed, err := mail.ParseAddress(from)
	if err != nil {
		return nil, fmt.Errorf("invalid EMAIL_FROM: %w", err)
	}
	return &SMTPSender{
		host: host, port: port, username: username, password: password,
		from: from, fromAddress: fromParsed.Address, fromName: fromName,
	}, nil
}

func (s *SMTPSender) Name() string { return "smtp" }

func (s *SMTPSender) Send(ctx context.Context, msg Message) error {
	to, err := mail.ParseAddress(strings.TrimSpace(msg.To))
	if err != nil {
		return fmt.Errorf("invalid recipient: %w", err)
	}
	subject := strings.NewReplacer("\r", " ", "\n", " ").Replace(msg.Subject)
	fromHeader := s.fromAddress
	if s.fromName != "" {
		fromHeader = mime.QEncoding.Encode("utf-8", s.fromName) + " <" + s.fromAddress + ">"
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
	err = s.deliver(ctx, to.Address, []byte(b.String()), s.port, s.port == 465)
	if err == nil {
		return nil
	}
	if s.port == 587 {
		fallbackErr := s.deliver(ctx, to.Address, []byte(b.String()), 465, true)
		if fallbackErr == nil {
			return nil
		}
		return fmt.Errorf("smtp delivery failed on port 587 (%v); port 465 fallback failed: %w", err, fallbackErr)
	}
	return err
}

func (s *SMTPSender) deliver(ctx context.Context, recipient string, body []byte, port int, implicitTLS bool) error {
	deliveryCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	addr := fmt.Sprintf("%s:%d", s.host, port)
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var err error
	if implicitTLS {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12})
	} else {
		conn, err = dialer.DialContext(deliveryCtx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("smtp connect: %w", err)
	}
	if deadline, ok := deliveryCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	client, err := smtp.NewClient(conn, s.host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp greeting: %w", err)
	}
	defer client.Close()

	if err := client.Hello("localhost"); err != nil {
		return fmt.Errorf("smtp hello: %w", err)
	}
	if !implicitTLS {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err := client.StartTLS(&tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}); err != nil {
				return fmt.Errorf("smtp STARTTLS: %w", err)
			}
		}
	}
	if s.username != "" {
		if err := client.Auth(smtp.PlainAuth("", s.username, s.password, s.host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := client.Mail(s.fromAddress); err != nil {
		return fmt.Errorf("smtp envelope sender: %w", err)
	}
	if err := client.Rcpt(recipient); err != nil {
		return fmt.Errorf("smtp recipient: %w", err)
	}
	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	if _, err := writer.Write(body); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("smtp message: %w", err)
	}
	if err := client.Quit(); err != nil {
		return fmt.Errorf("smtp quit: %w", err)
	}
	return nil
}
