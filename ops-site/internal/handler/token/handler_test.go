package token_test

import (
	"context"
	"encoding/json"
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
}

func (f *fakeService) ListTokens(ctx context.Context, q tokenhandler.TokenQueryParams) (*tokenhandler.TokenListResponse, error) {
	f.calls++
	return f.listResp, f.listErr
}

// 写动作 stubs，本任务不测
func (f *fakeService) DisableToken(context.Context, int) error { return nil }
func (f *fakeService) EnableToken(context.Context, int) error  { return nil }
func (f *fakeService) UpdateQuota(context.Context, int, int) error {
	return nil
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
