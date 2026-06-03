package alert

import "gorm.io/gorm"

type TestSecretGetter = secretGetter

func InitForTest(db *gorm.DB, secrets secretGetter, defaultChannels []string, dedupWindowSec, timeoutSec int) {
	// 重置 channels map，避免测试间污染
	mu.Lock()
	channels = map[string]Channel{}
	mu.Unlock()
	Init(db, secrets, defaultChannels, dedupWindowSec, timeoutSec)
}

type MockSMTPSender func(addr, from string, to []string, msg []byte) error

func (m MockSMTPSender) Send(addr, from string, to []string, msg []byte) error {
	return m(addr, from, to, msg)
}

func SetMockSMTP(mock MockSMTPSender) {
	mu.Lock()
	defer mu.Unlock()
	if ch, ok := channels["fallback_email"].(*emailChannel); ok {
		ch.sender = mock
	}
	if ch, ok := channels["email"].(*emailChannel); ok {
		ch.sender = mock
	}
}
