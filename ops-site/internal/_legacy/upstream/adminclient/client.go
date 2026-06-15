package adminclient

import (
	"context"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

// ActorCtxKey 是从 ctx 取 actor 的 key（由上层 handler/cron 注入）
type actorKey struct{}

var ActorCtxKey = actorKey{}

type Config struct {
	MainStationURL    string
	AdminAPITimeoutMs int
	BackoffMs         []int
}

type Client struct {
	cfg     Config
	secret  secret.Manager
	auditor audit.Auditor
	http    *http.Client
}

func New(cfg Config, sec secret.Manager, aud audit.Auditor) (*Client, error) {
	if cfg.MainStationURL == "" {
		return nil, ErrAdminClientMisconfig
	}
	if cfg.AdminAPITimeoutMs <= 0 || cfg.AdminAPITimeoutMs > 5000 {
		return nil, ErrAdminClientMisconfig
	}
	if sec == nil || aud == nil {
		return nil, ErrAdminClientMisconfig
	}
	return &Client{
		cfg:     cfg,
		secret:  sec,
		auditor: aud,
		http: &http.Client{
			Timeout: time.Duration(cfg.AdminAPITimeoutMs) * time.Millisecond,
		},
	}, nil
}

func actorFromCtx(ctx context.Context) string {
	if v, ok := ctx.Value(ActorCtxKey).(string); ok && v != "" {
		return v
	}
	return "ops-site:unknown"
}
