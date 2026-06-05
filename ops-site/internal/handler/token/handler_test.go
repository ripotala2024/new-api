package token_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
)

type fakeService struct {
	listResp *tokenhandler.TokenListResponse
	listErr  error
	calls    int

	disableErr  error
	enableErr   error
	quotaErr    error
	enableCalls int
	quotaCalls  int
	lastQuota   int
}

func (f *fakeService) ListTokens(ctx context.Context, q tokenhandler.TokenQueryParams) (*tokenhandler.TokenListResponse, error) {
	f.calls++
	return f.listResp, f.listErr
}

func (f *fakeService) DisableToken(context.Context, int) (int, error) {
	return 2, f.disableErr
}
func (f *fakeService) EnableToken(context.Context, int) (int, error) {
	f.enableCalls++
	return 1, f.enableErr
}
func (f *fakeService) UpdateQuota(_ context.Context, _ int, q int) (int, error) {
	f.quotaCalls++
	f.lastQuota = q
	return q, f.quotaErr
}

func TestListHandler_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{listResp: &tokenhandler.TokenListResponse{
		Success:  true,
		Data:     []tokenhandler.TokenDTO{{ID: 1, Key: "sk-a***5678"}},
		Total:    1,
		Page:     1,
		PageSize: 50,
	}}
	h := tokenhandler.New(svc)

	r := gin.New()
	r.GET("/api/v1/tokens", h.List)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tokens?page=1&page_size=50", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var got tokenhandler.TokenListResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.Total != 1 || len(got.Data) != 1 {
		t.Errorf("unexpected payload: %+v", got)
	}
}

func TestListHandler_BadParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.GET("/api/v1/tokens", h.List)

	// page_size 超过 200
	req := httptest.NewRequest(http.MethodGet, "/api/v1/tokens?page=1&page_size=500", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestDisableHandler_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.POST("/api/v1/tokens/:id/disable", h.Disable)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens/7/disable", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestUpdateQuotaHandler_BadBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.PUT("/api/v1/tokens/:id/quota", h.UpdateQuota)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/tokens/7/quota",
		strings.NewReader(`{"quota": -10}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

// C7: Enable handler 三例
func TestEnableHandler_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.POST("/api/v1/tokens/:id/enable", h.Enable)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens/7/enable", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if svc.enableCalls != 1 {
		t.Errorf("expected 1 enable call, got %d", svc.enableCalls)
	}
	// P2: 验证 WriteResponse 结构 + data.status
	var resp tokenhandler.WriteResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Success {
		t.Errorf("expected success=true")
	}
	if resp.Data.TokenID != 7 {
		t.Errorf("expected token_id=7, got %d", resp.Data.TokenID)
	}
	if resp.Data.Status == nil || *resp.Data.Status != 1 {
		t.Errorf("expected status=1, got %v", resp.Data.Status)
	}
}

func TestEnableHandler_BadID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.POST("/api/v1/tokens/:id/enable", h.Enable)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens/abc/enable", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d", w.Code)
	}
}

func TestEnableHandler_SvcErr(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{enableErr: errors.New("upstream 500")}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.POST("/api/v1/tokens/:id/enable", h.Enable)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens/7/enable", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Errorf("expected 502, got %d", w.Code)
	}
}

// C8: UpdateQuota OK + SvcErr
func TestUpdateQuotaHandler_OK(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.PUT("/api/v1/tokens/:id/quota", h.UpdateQuota)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/tokens/7/quota",
		strings.NewReader(`{"quota":500}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	if svc.quotaCalls != 1 || svc.lastQuota != 500 {
		t.Errorf("expected quota=500 once, got calls=%d quota=%d", svc.quotaCalls, svc.lastQuota)
	}
	// P2: 验证 WriteResponse 结构 + data.quota（status 不应出现）
	var resp tokenhandler.WriteResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !resp.Success {
		t.Errorf("expected success=true")
	}
	if resp.Data.Quota == nil || *resp.Data.Quota != 500 {
		t.Errorf("expected quota=500, got %v", resp.Data.Quota)
	}
	if resp.Data.Status != nil {
		t.Errorf("status must be omitted for update_quota, got %v", *resp.Data.Status)
	}
}

// C8b: quota=0 不应被 binding 拒绝（C1 修复回归测试）
func TestUpdateQuotaHandler_ZeroQuotaAllowed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.PUT("/api/v1/tokens/:id/quota", h.UpdateQuota)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/tokens/7/quota",
		strings.NewReader(`{"quota":0}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("quota=0 应被允许（C1）, got %d body=%s", w.Code, w.Body.String())
	}
	if svc.quotaCalls != 1 || svc.lastQuota != 0 {
		t.Errorf("expected quota=0 once, got calls=%d quota=%d", svc.quotaCalls, svc.lastQuota)
	}
}

// C10: parseIDParam 异常路径
func TestDisableHandler_BadID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.POST("/api/v1/tokens/:id/disable", h.Disable)

	for _, badID := range []string{"abc", "-1", "0"} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens/"+badID+"/disable", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("badID=%s: expected 400, got %d", badID, w.Code)
		}
	}
}

// C2: ErrTokenNotFound → 404
func TestDisableHandler_NotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeService{disableErr: fmt.Errorf("snapshot: %w", tokenhandler.ErrTokenNotFound)}
	h := tokenhandler.New(svc)
	r := gin.New()
	r.POST("/api/v1/tokens/:id/disable", h.Disable)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/tokens/9999/disable", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d", w.Code)
	}
}
