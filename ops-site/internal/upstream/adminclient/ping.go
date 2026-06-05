package adminclient

import (
	"context"
	"fmt"
	"net/http"
	"strings"
)

const pingPath = "/api/status"

// Ping performs a lightweight, non-mutating probe against the main station API.
func (c *Client) Ping(ctx context.Context) error {
	token, userId, err := c.authHeaders(ctx)
	if err != nil {
		return fmt.Errorf("adminclient ping %s: %w", pingPath, err)
	}
	url := strings.TrimRight(c.cfg.MainStationURL, "/") + pingPath
	_, err = c.doOnce(ctx, http.MethodGet, url, nil, token, userId)
	if err != nil {
		return fmt.Errorf("adminclient ping %s: %w", pingPath, err)
	}
	return nil
}
