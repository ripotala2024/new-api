package modeltest

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type muxRouter struct {
	mux    *http.ServeMux
	prefix string
}

func (r muxRouter) Handle(method, pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc(method+" "+r.prefix+pattern, h)
}

func mountForTest(t *testing.T, deps shell.Deps) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	f := NewFeature()
	f.Mount(muxRouter{mux: mux, prefix: "/f/modeltest"}, deps)
	return mux
}

// TestMountRedirectsPageToApp 页面已迁移为 SPA 原生页：旧地址重定向到外壳中的同一页面。
func TestMountRedirectsPageToApp(t *testing.T) {
	mux := mountForTest(t, shell.Deps{})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/f/modeltest/", nil))

	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/app/#%2Ff%2Fmodeltest%2F", rec.Header().Get("Location"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

// TestMountDegradedTemplateStorage 本地库不可用时目录/内置模板/模板列表仍可用，写操作回 503。
func TestMountDegradedTemplateStorage(t *testing.T) {
	mux := mountForTest(t, shell.Deps{})

	for _, path := range []string{
		"/f/modeltest/api/catalog",
		"/f/modeltest/api/prompts",
		"/f/modeltest/api/templates",
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, rec.Code, "path=%s", path)
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/f/modeltest/api/templates", bytes.NewBufferString(`{"name":"t","prompt":"p"}`)))
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), "error")
}

func TestFeatureMetadata(t *testing.T) {
	f := NewFeature()
	assert.Equal(t, "modeltest", f.ID())
	assert.Equal(t, "模型测试", f.Title())
	assert.Nil(t, f.Jobs())
	assert.NotEmpty(t, f.Migrations())
}
