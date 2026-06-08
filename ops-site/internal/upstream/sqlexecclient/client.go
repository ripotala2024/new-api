package sqlexecclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

// Client SqlExec HTTP 客户端
type Client struct {
	baseURL    string
	httpClient *http.Client
	semaphore  chan struct{} // 并发控制

	// secret store + bootstrap fallback
	//
	// 铁律 5：admin token / user_id 必经 secret.Get；secretMgr 在 New 内必须非 nil。
	// bootstrapToken / bootstrapUserId 仅在 secret store 未命中（dev/首次部署）时兜底，
	// 并打 WARNING。
	secretMgr        secret.Manager
	bootstrapToken   string
	bootstrapUserId  string

	envWarnOnce sync.Once
}

// New 创建客户端实例
//
// secretMgr 必传：admin token 优先经 `secret.Manager.Get(ctx,"mainstation_admin_token")` 取。
// 当 secret store 未命中且 cfg.AdminToken/env OPS_SITE_ADMIN_TOKEN_BOOTSTRAP 提供时，
// 走 bootstrap fallback 并在每个 Exec 打一次 WARNING（dev 临时方案）。
// 三处皆空 → 返回 ErrNoAdminToken，调用方应让 client = nil 并在调用点做 nil 守护
// （由 handler 层映射到 503 + upstream_unavailable）。
func New(cfg *Config, secretMgr secret.Manager, opts ...Option) (*Client, error) {
	if secretMgr == nil {
		return nil, fmt.Errorf("sqlexecclient: secret manager is required")
	}

	bootstrap := cfg.AdminToken
	if bootstrap == "" {
		bootstrap = os.Getenv("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP")
	}
	bootstrapUid := cfg.AdminUserId
	if bootstrapUid == "" {
		bootstrapUid = os.Getenv("OPS_SITE_ADMIN_USER_ID")
	}

	// 启动期探一次 secret store；若未命中且无 bootstrap → 视为未就绪
	probeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, secretErr := secretMgr.Get(probeCtx, "mainstation_admin_token")
	hasSecret := secretErr == nil
	if !hasSecret && !errors.Is(secretErr, secret.ErrSecretNotFound) {
		// 解密失败 / DB 异常等真实错误，不该被静默成 fallback
		return nil, fmt.Errorf("sqlexecclient: probe secret store: %w", secretErr)
	}
	if !hasSecret && bootstrap == "" {
		return nil, ErrNoAdminToken
	}
	// user id 同步探：secret store 命中即可；未命中也容忍 bootstrap fallback
	_, uidErr := secretMgr.Get(probeCtx, "mainstation_admin_user_id")
	hasUidSecret := uidErr == nil
	if !hasUidSecret && !errors.Is(uidErr, secret.ErrSecretNotFound) {
		return nil, fmt.Errorf("sqlexecclient: probe user id: %w", uidErr)
	}
	if !hasUidSecret && bootstrapUid == "" {
		return nil, ErrNoAdminToken
	}

	timeout := time.Duration(cfg.SqlExecTimeoutMs) * time.Millisecond
	if timeout == 0 {
		timeout = 5000 * time.Millisecond
	}

	maxConcurrency := cfg.SqlExecMaxConcurrency
	if maxConcurrency == 0 {
		maxConcurrency = 4
	}

	c := &Client{
		baseURL:         cfg.MainStationURL,
		httpClient:      &http.Client{Timeout: timeout},
		semaphore:       make(chan struct{}, maxConcurrency),
		secretMgr:       secretMgr,
		bootstrapToken:  bootstrap,
		bootstrapUserId: bootstrapUid,
	}

	for _, opt := range opts {
		opt(c)
	}

	return c, nil
}

// resolveAuth 取 admin token + user id：secret store 优先，未命中时回退到 bootstrap（带 WARNING once）
func (c *Client) resolveAuth(ctx context.Context) (token, userId string, err error) {
	tok, tokErr := c.secretMgr.Get(ctx, "mainstation_admin_token")
	if tokErr != nil {
		if !errors.Is(tokErr, secret.ErrSecretNotFound) {
			return "", "", fmt.Errorf("sqlexecclient: secret.Get token: %w", tokErr)
		}
		if c.bootstrapToken == "" {
			return "", "", ErrNoAdminToken
		}
		tok = c.bootstrapToken
		c.warnBootstrapOnce()
	}

	uid, uidErr := c.secretMgr.Get(ctx, "mainstation_admin_user_id")
	if uidErr != nil {
		if !errors.Is(uidErr, secret.ErrSecretNotFound) {
			return "", "", fmt.Errorf("sqlexecclient: secret.Get user id: %w", uidErr)
		}
		if c.bootstrapUserId == "" {
			return "", "", ErrNoAdminToken
		}
		uid = c.bootstrapUserId
		c.warnBootstrapOnce()
	}
	return tok, uid, nil
}

func (c *Client) warnBootstrapOnce() {
	c.envWarnOnce.Do(func() {
		fmt.Println("[sqlexecclient] WARNING: admin auth from bootstrap fallback; run `ops-site bootstrap-secret-store` to wire secret store")
	})
}

// Exec 执行 SQL 模板
func (c *Client) Exec(ctx context.Context, name string, params map[string]interface{}) (*QueryResult, error) {
	// receiver 守护：dev 模式下 admin token 缺失时 New 返回 nil，调用方若忘记守护
	// 直接调 Exec 会在 semaphore 通道操作上 nil deref。这里返回类型化错误，
	// 由 handler 层映射到 503 友好响应（参考 cmd/ops-site/main.go 中 probe_tick 的守护）。
	if c == nil {
		return nil, ErrClientUnavailable
	}
	// 1. semaphore 排队
	select {
	case c.semaphore <- struct{}{}:
		defer func() { <-c.semaphore }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	// 2. 取 token + user id（铁律 5：每次都过 secret.Get；旋转后立即生效）
	token, userId, err := c.resolveAuth(ctx)
	if err != nil {
		return nil, err
	}

	// 3. 构造请求
	reqBody := Request{
		Name:   name,
		Params: params,
	}
	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/api/sql/exec", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("New-Api-User", userId)

	// 4. 发送请求
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	// 5. 解析响应
	var apiResp Response
	if err := json.NewDecoder(resp.Body).Decode(&apiResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	// 6. 错误码映射
	if !apiResp.Success {
		return nil, mapCode(apiResp.Code)
	}

	// 7. 解析 data 为 QueryResult
	var result QueryResult
	if err := json.Unmarshal(apiResp.Data, &result); err != nil {
		return nil, fmt.Errorf("unmarshal query result: %w", err)
	}

	return &result, nil
}

// MustAuth 公开方法，返回当前 admin token + user id（从 secret store 或 bootstrap）
func (c *Client) MustAuth(ctx context.Context) (token, userId string, err error) {
	return c.resolveAuth(ctx)
}
