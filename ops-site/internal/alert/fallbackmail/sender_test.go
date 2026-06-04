package fallbackmail

import (
	"context"
	"fmt"
	"net"
	"strings"
	"testing"
)

func TestSender_Configured(t *testing.T) {
	s := NewSender(Config{})
	if s.Configured() {
		t.Error("empty config should not be configured")
	}

	s2 := NewSender(Config{
		Host: "smtp.example.com",
		Port: 587,
		User: "u",
		Pass: "p",
		From: "a@b.com",
		To:   "c@d.com",
	})
	if !s2.Configured() {
		t.Error("full config should be configured")
	}
}

func TestSender_Send_NotConfigured(t *testing.T) {
	s := NewSender(Config{})
	err := s.Send(context.Background(), "subj", "body")
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Errorf("expected 'not configured' error, got: %v", err)
	}
}

func TestSender_Send_STARTTLS_Mock(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("cannot listen:", err)
	}
	defer ln.Close()

	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var portInt int
	if _, err := fmt.Sscanf(port, "%d", &portInt); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("220 mock\r\n"))
	}()

	s := NewSender(Config{
		Host: "127.0.0.1",
		Port: portInt,
		User: "u",
		Pass: "p",
		From: "a@b.com",
		To:   "c@d.com",
	})
	err = s.Send(context.Background(), "test", "body")
	if err == nil {
		t.Error("expected mock SMTP server to fail")
	}
	<-done
}

func TestConfig_Recipients(t *testing.T) {
	c := Config{To: " a@b.com , c@d.com , "}
	r := c.Recipients()
	if len(r) != 2 || r[0] != "a@b.com" || r[1] != "c@d.com" {
		t.Errorf("unexpected recipients: %v", r)
	}
}
