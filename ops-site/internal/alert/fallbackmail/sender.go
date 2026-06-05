package fallbackmail

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// Sender is the fallback SMTP mail sender.
// It is used as a last-resort alert channel when all primary channels fail.
type Sender struct{ cfg Config }

// NewSender creates a Sender from a Config.
func NewSender(cfg Config) *Sender { return &Sender{cfg: cfg} }

// Configured returns true when the config passes validation.
func (s *Sender) Configured() bool { return s.cfg.Validate() == nil }

// Send dials the configured SMTP server and delivers a plain-text alert email.
// Port 465 uses implicit TLS; ports 587 and 25 use STARTTLS.
func (s *Sender) Send(ctx context.Context, subject, body string) error {
	if err := s.cfg.Validate(); err != nil {
		return fmt.Errorf("fallbackmail: not configured: %w", err)
	}

	addr := fmt.Sprintf("%s:%d", s.cfg.Host, s.cfg.Port)
	msg := buildMIME(s.cfg.From, s.cfg.Recipients(), subject, body)

	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(15 * time.Second)
	}

	if s.cfg.Port == 465 {
		return s.sendSSL(addr, deadline, msg)
	}
	return s.sendSTARTTLS(addr, deadline, msg)
}

// sendSSL dials with implicit TLS (port 465).
func (s *Sender) sendSSL(addr string, deadline time.Time, msg []byte) error {
	conn, err := tls.DialWithDialer(
		&net.Dialer{Deadline: deadline},
		"tcp", addr,
		&tls.Config{ServerName: s.cfg.Host}, //nolint:gosec
	)
	if err != nil {
		return fmt.Errorf("fallbackmail: tls dial: %w", err)
	}
	defer conn.Close()

	// Set deadline on the underlying conn so all subsequent SMTP I/O
	// (greeting, AUTH, MAIL, RCPT, DATA, QUIT) is also time-bounded.
	// net.Dialer.Deadline only covers the TCP/TLS handshake phase.
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("fallbackmail: set deadline: %w", err)
	}

	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		return fmt.Errorf("fallbackmail: smtp client: %w", err)
	}
	return sendSMTP(c, s.cfg, msg)
}

// sendSTARTTLS dials plain TCP then upgrades with STARTTLS (port 587/25).
func (s *Sender) sendSTARTTLS(addr string, deadline time.Time, msg []byte) error {
	dialer := &net.Dialer{Deadline: deadline}
	conn, err := dialer.Dial("tcp", addr)
	if err != nil {
		return fmt.Errorf("fallbackmail: dial: %w", err)
	}

	// Set deadline on the conn so STARTTLS upgrade and all subsequent SMTP
	// I/O (greeting, AUTH, MAIL, RCPT, DATA, QUIT) is also time-bounded.
	// net.Dialer.Deadline only covers the TCP connection phase.
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return fmt.Errorf("fallbackmail: set deadline: %w", err)
	}

	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("fallbackmail: smtp client: %w", err)
	}
	defer c.Close()

	if err := c.StartTLS(&tls.Config{ServerName: s.cfg.Host}); err != nil { //nolint:gosec
		return fmt.Errorf("fallbackmail: starttls: %w", err)
	}
	return sendSMTP(c, s.cfg, msg)
}

// sendSMTP performs Auth → Mail → Rcpt → Data over an established SMTP client.
func sendSMTP(c *smtp.Client, cfg Config, msg []byte) error {
	auth := smtp.PlainAuth("", cfg.User, cfg.Pass, cfg.Host)
	if err := c.Auth(auth); err != nil {
		return fmt.Errorf("fallbackmail: auth: %w", err)
	}
	if err := c.Mail(cfg.From); err != nil {
		return fmt.Errorf("fallbackmail: MAIL FROM: %w", err)
	}
	for _, rcpt := range cfg.Recipients() {
		if err := c.Rcpt(rcpt); err != nil {
			return fmt.Errorf("fallbackmail: RCPT TO %s: %w", rcpt, err)
		}
	}
	wc, err := c.Data()
	if err != nil {
		return fmt.Errorf("fallbackmail: DATA: %w", err)
	}
	if _, err := wc.Write(msg); err != nil {
		_ = wc.Close()
		return fmt.Errorf("fallbackmail: write body: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("fallbackmail: close data: %w", err)
	}
	return c.Quit()
}

// buildMIME constructs a minimal RFC 822 / MIME plain-text message.
func buildMIME(from string, to []string, subject, body string) []byte {
	var sb strings.Builder
	sb.WriteString("From: " + from + "\r\n")
	sb.WriteString("To: " + strings.Join(to, ", ") + "\r\n")
	sb.WriteString("Subject: " + subject + "\r\n")
	sb.WriteString("MIME-Version: 1.0\r\n")
	sb.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	sb.WriteString("\r\n")
	sb.WriteString(body)
	return []byte(sb.String())
}
