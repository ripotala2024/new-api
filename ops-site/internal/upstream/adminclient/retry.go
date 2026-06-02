package adminclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

type apiResponse struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// authHeaders 每次都从 secret store 拉，避免 token 旋转后旧值被缓存（铁律 5）
func (c *Client) authHeaders(ctx context.Context) (token, userId string, err error) {
	token, err = c.secret.Get(ctx, "mainstation_admin_token")
	if err != nil {
		return "", "", fmt.Errorf("get admin token: %w", err)
	}
	userId, err = c.secret.Get(ctx, "mainstation_admin_user_id")
	if err != nil {
		return "", "", fmt.Errorf("get admin user id: %w", err)
	}
	return token, userId, nil
}

// putJSON 走重试链路 + 5xx 退避；401 立即返回不重试；context 截断也立即返回
func (c *Client) putJSON(ctx context.Context, path string, body any) (*apiResponse, error) {
	url := strings.TrimRight(c.cfg.MainStationURL, "/") + path
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal body: %w", err)
	}
	token, userId, err := c.authHeaders(ctx)
	if err != nil {
		return nil, err
	}

	attempts := append([]int{0}, c.cfg.BackoffMs...) // 第一次立即试，后续按 backoff 等
	var lastErr error
	for i, wait := range attempts {
		if wait > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(wait) * time.Millisecond):
			}
		}
		resp, err := c.doOnce(ctx, http.MethodPut, url, payload, token, userId)
		if err == nil {
			return resp, nil
		}
		if errors.Is(err, ErrAdminTokenInvalid) {
			return nil, err // 401 不重试
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return nil, err
		}
		lastErr = err
		log.Printf("[adminclient] PUT %s attempt %d/%d failed: %v", path, i+1, len(attempts), err)
	}
	if lastErr == nil {
		lastErr = ErrAdminAPIServerError
	}
	return nil, lastErr
}

func (c *Client) doOnce(ctx context.Context, method, url string, payload []byte, token, userId string) (*apiResponse, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("new request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("New-Api-User", userId)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, ErrAdminTokenInvalid
	}
	if resp.StatusCode >= 500 {
		return nil, fmt.Errorf("%w: status=%d body=%s", ErrAdminAPIServerError, resp.StatusCode, truncate(bodyBytes, 200))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d: %s", resp.StatusCode, truncate(bodyBytes, 200))
	}

	var api apiResponse
	if err := json.Unmarshal(bodyBytes, &api); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAdminAPIBadResponse, err)
	}
	if !api.Success {
		return nil, &APIError{Message: api.Message}
	}
	return &api, nil
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "..."
}
