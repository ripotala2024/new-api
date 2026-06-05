package sqlexecclient

import (
	"context"
	"sync"

	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

// fakeSecretMgr 是一个仅用于 sqlexecclient 单测的 in-memory secret.Manager。
//
// 测试场景：
//   - 默认构造（newFakeSecretMgr()）：空 store；客户端会回退到 cfg.AdminToken / env。
//   - newFakeSecretMgrWithToken(s)：预置 mainstation_admin_token=s；用于校验 Exec 走 secret 路径。
type fakeSecretMgr struct {
	mu   sync.Mutex
	data map[string]string
}

func newFakeSecretMgr() *fakeSecretMgr {
	return &fakeSecretMgr{data: map[string]string{}}
}

func newFakeSecretMgrWithToken(token string) *fakeSecretMgr {
	m := newFakeSecretMgr()
	m.data["mainstation_admin_token"] = token
	m.data["mainstation_admin_user_id"] = "1"
	return m
}

func (m *fakeSecretMgr) Set(_ context.Context, name, plaintext string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[name] = plaintext
	return nil
}

func (m *fakeSecretMgr) Get(_ context.Context, name string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[name]
	if !ok {
		return "", secret.ErrSecretNotFound
	}
	return v, nil
}

func (m *fakeSecretMgr) Delete(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, name)
	return nil
}

func (m *fakeSecretMgr) List(_ context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.data))
	for k := range m.data {
		out = append(out, k)
	}
	return out, nil
}

var _ secret.Manager = (*fakeSecretMgr)(nil)
