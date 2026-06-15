package adminclient

import (
	"context"
	"sync"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

type fakeSecret struct {
	mu      sync.Mutex
	store   map[string]string
	getErr  error
	getCall int
}

func newFakeSecret(token, userId string) *fakeSecret {
	return &fakeSecret{store: map[string]string{
		"mainstation_admin_token":   token,
		"mainstation_admin_user_id": userId,
	}}
}

func (f *fakeSecret) Set(_ context.Context, name, plain string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.store[name] = plain
	return nil
}

func (f *fakeSecret) Get(_ context.Context, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getCall++
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.store[name]
	if !ok {
		return "", secret.ErrSecretNotFound
	}
	return v, nil
}

func (f *fakeSecret) Delete(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.store, name)
	return nil
}

func (f *fakeSecret) List(_ context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.store))
	for k := range f.store {
		out = append(out, k)
	}
	return out, nil
}

type fakeAuditEntry struct {
	Actor, Action, ObjectType, ObjectId, Before, After, Context string
}

type fakeAuditor struct {
	mu      sync.Mutex
	entries []fakeAuditEntry
	err     error
	failOn  string // 触发失败的 action 子串（用于"audit pending 失败"用例）
}

func (f *fakeAuditor) Write(_ context.Context, actor, action, objectType, objectId, beforeJSON, afterJSON, contextJSON string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failOn != "" && contains(action, f.failOn) {
		return f.err
	}
	if f.err != nil && f.failOn == "" {
		return f.err
	}
	f.entries = append(f.entries, fakeAuditEntry{actor, action, objectType, objectId, beforeJSON, afterJSON, contextJSON})
	return nil
}

func (f *fakeAuditor) snapshot() []fakeAuditEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeAuditEntry, len(f.entries))
	copy(out, f.entries)
	return out
}

func contains(s, sub string) bool {
	return len(sub) > 0 && len(s) >= len(sub) && (s == sub || (len(s) > len(sub) && (indexOf(s, sub) >= 0)))
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

var (
	_ secret.Manager = (*fakeSecret)(nil)
	_ audit.Auditor  = (*fakeAuditor)(nil)
)
