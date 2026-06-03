package alert

import (
	"context"
	"testing"
)

type secretGetterFunc func(ctx context.Context, name string) (string, error)

func (f secretGetterFunc) Get(ctx context.Context, name string) (string, error) { return f(ctx, name) }

func TestEmailChannel_MainVsFallback(t *testing.T) {
	var capturedAddr string
	mock := MockSMTPSender(func(addr, from string, to []string, msg []byte) error {
		capturedAddr = addr
		return nil
	})

	secrets := secretGetterFunc(func(_ context.Context, name string) (string, error) {
		m := map[string]string{
			"alert.smtp.host":          "main.smtp",
			"alert.smtp.port":          "587",
			"alert.smtp.user":          "u@main.com",
			"alert.smtp_fallback.host": "fb.smtp",
			"alert.smtp_fallback.port": "587",
			"alert.smtp_fallback.user": "u@fb.com",
		}
		return m[name], nil
	})

	mainCh := &emailChannel{fallback: false, secrets: secrets, sender: mock}
	_ = mainCh.Send(context.Background(), Event{Title: "t", Body: "b"})
	if capturedAddr != "main.smtp:587" {
		t.Fatalf("want main.smtp:587, got %s", capturedAddr)
	}

	fbCh := &emailChannel{fallback: true, secrets: secrets, sender: mock}
	_ = fbCh.Send(context.Background(), Event{Title: "t", Body: "b"})
	if capturedAddr != "fb.smtp:587" {
		t.Fatalf("want fb.smtp:587, got %s", capturedAddr)
	}
}
