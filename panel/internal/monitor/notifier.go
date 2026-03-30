package monitor

import (
	"crypto/tls"
	"fmt"
	"log"
	"net/smtp"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

type SMTPConfig struct {
	Server     string
	Port       int
	Account    string
	From       string
	Token      string
	SSLEnabled bool
}

type Notifier struct {
	pgDB *sqlx.DB
	cfg  *SMTPConfig
}

func NewNotifier(pgDB *sqlx.DB) *Notifier {
	return &Notifier{pgDB: pgDB}
}

func (n *Notifier) loadSMTPConfig() error {
	if n.cfg != nil {
		return nil
	}

	type Option struct {
		Key   string `db:"key"`
		Value string `db:"value"`
	}

	keys := []string{"SMTPServer", "SMTPPort", "SMTPAccount", "SMTPFrom", "SMTPToken", "SMTPSSLEnabled"}
	query, args, _ := sqlx.In("SELECT key, value FROM options WHERE key IN (?)", keys)
	query = n.pgDB.Rebind(query)

	var opts []Option
	if err := n.pgDB.Select(&opts, query, args...); err != nil {
		return fmt.Errorf("load SMTP config: %w", err)
	}

	cfg := &SMTPConfig{Port: 587}
	for _, o := range opts {
		switch o.Key {
		case "SMTPServer":
			cfg.Server = o.Value
		case "SMTPPort":
			fmt.Sscanf(o.Value, "%d", &cfg.Port)
		case "SMTPAccount":
			cfg.Account = o.Value
		case "SMTPFrom":
			cfg.From = o.Value
		case "SMTPToken":
			cfg.Token = o.Value
		case "SMTPSSLEnabled":
			cfg.SSLEnabled = o.Value == "true" || o.Value == "1"
		}
	}

	if cfg.Server == "" {
		return fmt.Errorf("SMTP not configured")
	}

	n.cfg = cfg
	return nil
}

func (n *Notifier) SendEmail(subject, content string) error {
	if err := n.loadSMTPConfig(); err != nil {
		return err
	}

	from := n.cfg.From
	if from == "" {
		from = n.cfg.Account
	}

	to := n.cfg.Account // 默认发给管理员自己

	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nContent-Type: text/html; charset=UTF-8\r\nDate: %s\r\n\r\n%s",
		from, to, subject, time.Now().Format(time.RFC1123Z), content)

	auth := smtp.PlainAuth("", n.cfg.Account, n.cfg.Token, n.cfg.Server)
	addr := fmt.Sprintf("%s:%d", n.cfg.Server, n.cfg.Port)

	if n.cfg.SSLEnabled || n.cfg.Port == 465 {
		return n.sendWithTLS(addr, auth, from, to, msg)
	}

	return smtp.SendMail(addr, auth, from, []string{to}, []byte(msg))
}

func (n *Notifier) sendWithTLS(addr string, auth smtp.Auth, from, to, msg string) error {
	tlsConfig := &tls.Config{ServerName: n.cfg.Server}
	conn, err := tls.Dial("tcp", addr, tlsConfig)
	if err != nil {
		return err
	}
	client, err := smtp.NewClient(conn, n.cfg.Server)
	if err != nil {
		return err
	}
	defer client.Close()

	if err = client.Auth(auth); err != nil {
		return err
	}
	if err = client.Mail(from); err != nil {
		return err
	}
	for _, rcpt := range strings.Split(to, ";") {
		if err = client.Rcpt(strings.TrimSpace(rcpt)); err != nil {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	w.Write([]byte(msg))
	w.Close()
	return client.Quit()
}

func (n *Notifier) ReloadConfig() {
	n.cfg = nil
	if err := n.loadSMTPConfig(); err != nil {
		log.Printf("[notifier] reload SMTP config failed: %v", err)
	}
}
