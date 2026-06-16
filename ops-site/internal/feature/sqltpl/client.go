package sqltpl

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
)

// templateAdminClient 调用主站 /api/sql/templates REST，复用 station 凭据。
// 模板 CRUD 不在共享 Upstream 契约内，故 feature 内自建薄 client（不改契约签名）。
type templateAdminClient struct {
	st station.Station
	hc *http.Client
}

func newTemplateClient(st station.Station) *templateAdminClient {
	return &templateAdminClient{st: st, hc: &http.Client{Timeout: 15 * time.Second}}
}

func (c *templateAdminClient) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.st.BaseURL+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.st.SK)
	req.Header.Set("New-Api-User", strconv.Itoa(c.st.UID))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, &upstream.UpstreamError{Station: c.st.ID, Code: "transport", Msg: err.Error()}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, &upstream.UpstreamError{
			Station: c.st.ID, Code: fmt.Sprintf("%d", resp.StatusCode), Msg: string(raw)}
	}
	return raw, nil
}

func (c *templateAdminClient) List(ctx context.Context) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/api/sql/templates", nil)
}
func (c *templateAdminClient) Get(ctx context.Context, name string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, "/api/sql/templates/"+name, nil)
}
func (c *templateAdminClient) Create(ctx context.Context, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPost, "/api/sql/templates", body)
}
func (c *templateAdminClient) Update(ctx context.Context, name string, body []byte) ([]byte, error) {
	return c.do(ctx, http.MethodPut, "/api/sql/templates/"+name, body)
}
func (c *templateAdminClient) Delete(ctx context.Context, name string) ([]byte, error) {
	return c.do(ctx, http.MethodDelete, "/api/sql/templates/"+name, nil)
}
func (c *templateAdminClient) Toggle(ctx context.Context, name string) ([]byte, error) {
	return c.do(ctx, http.MethodPatch, "/api/sql/templates/"+name+"/toggle", nil)
}
