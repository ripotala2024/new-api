package sqlexecclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// GetTemplate 查询模板是否存在
func (c *Client) GetTemplate(ctx context.Context, name string) (bool, error) {
	token, userId, err := c.resolveAuth(ctx)
	if err != nil {
		return false, err
	}
	url := fmt.Sprintf("%s/api/sql/templates/%s", c.baseURL, name)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("New-Api-User", userId)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return false, nil
	}
	if resp.StatusCode == 200 {
		return true, nil
	}
	return false, fmt.Errorf("unexpected status %d", resp.StatusCode)
}

// CreateTemplate 创建新模板
func (c *Client) CreateTemplate(ctx context.Context, jsonData []byte) error {
	token, userId, err := c.resolveAuth(ctx)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/api/sql/templates", c.baseURL)
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(jsonData))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("New-Api-User", userId)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var apiResp Response
		json.NewDecoder(resp.Body).Decode(&apiResp)
		return fmt.Errorf("create failed: %s", apiResp.Message)
	}
	return nil
}

// UpdateTemplate 更新已有模板
func (c *Client) UpdateTemplate(ctx context.Context, name string, jsonData []byte) error {
	token, userId, err := c.resolveAuth(ctx)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/api/sql/templates/%s", c.baseURL, name)
	req, err := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(jsonData))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("New-Api-User", userId)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var apiResp Response
		json.NewDecoder(resp.Body).Decode(&apiResp)
		return fmt.Errorf("update failed: %s", apiResp.Message)
	}
	return nil
}
