package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func newAdminContextWithReq(method, target string, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	c.Request = req
	c.Set("role", common.RoleRootUser)
	c.Set("id", 1)
	return c, w
}

func TestPreviewRenameGroup_MissingParams(t *testing.T) {
	c, w := newAdminContextWithReq(http.MethodGet, "/api/group/rename/preview", "")
	PreviewRenameGroup(c)
	if w.Code != http.StatusOK {
		t.Errorf("expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"success":false`) {
		t.Errorf("expected success:false, got %s", w.Body.String())
	}
}

func TestRenameGroup_BadJSON(t *testing.T) {
	c, w := newAdminContextWithReq(http.MethodPost, "/api/group/rename", "{not json")
	RenameGroup(c)
	if !strings.Contains(w.Body.String(), `"success":false`) {
		t.Errorf("expected success:false, got %s", w.Body.String())
	}
}
