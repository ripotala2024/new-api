package alert

import (
	"context"
	"fmt"
	"net/smtp"
)

type smtpSender interface {
	Send(addr, from string, to []string, msg []byte) error
}

type realSMTPSender struct{}

func (r *realSMTPSender) Send(addr, from string, to []string, msg []byte) error {
	return smtp.SendMail(addr, nil, from, to, msg)
}

type emailChannel struct {
	fallback bool
	secrets  secretGetter
	sender   smtpSender
}

func (e *emailChannel) Name() string {
	if e.fallback {
		return "fallback_email"
	}
	return "email"
}

func (e *emailChannel) Send(ctx context.Context, event Event) error {
	prefix := "alert.smtp"
	if e.fallback {
		prefix = "alert.smtp_fallback"
	}
	host, err := e.secrets.Get(ctx, prefix+".host")
	if err != nil || host == "" {
		return fmt.Errorf("email: smtp host not configured")
	}
	port, _ := e.secrets.Get(ctx, prefix+".port")
	if port == "" {
		port = "587"
	}
	user, _ := e.secrets.Get(ctx, prefix+".user")
	pass, _ := e.secrets.Get(ctx, prefix+".pass")
	from, _ := e.secrets.Get(ctx, prefix+".from")
	if from == "" {
		from = user
	}

	addr := host + ":" + port
	_ = pass // auth via PlainAuth if needed

	msg := []byte("From: " + from + "\r\n" +
		"To: " + from + "\r\n" +
		"Subject: " + event.Title + "\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		event.Body)

	s := e.sender
	if s == nil {
		s = &realSMTPSender{}
	}
	return s.Send(addr, from, []string{from}, msg)
}
