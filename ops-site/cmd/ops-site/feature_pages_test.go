package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/auth"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/server"
)

func TestFeaturePagesDoNotDisplayLiteralNewlines(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("OPS_SECRET_KEY", testSecretKey)
	deps, store, err := buildDeps(&config.Config{}, featureMigrations())
	require.NoError(t, err)
	t.Cleanup(store.Close)

	mgr := auth.New([]byte(testSecretKey))
	handler := server.New(server.Options{Auth: mgr, AdminUser: "ops", AllFeatures: allFeatures(), Deps: deps}).Handler()
	paths := []string{"/f/dashboard/", "/f/channel/", "/f/errmon/", "/f/latmon/", "/f/datasource/", "/f/datasource/operate"}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: mgr.Sign("ops", time.Now().Add(time.Hour))})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Header().Get("Content-Type"), "text/html")

			doc, err := html.Parse(rec.Body)
			require.NoError(t, err)
			// HTML 解析器会把 <head> 中误写的普通文本移入正文。
			for node := range doc.Descendants() {
				if node.Type == html.TextNode && node.Parent.Data == "body" {
					assert.NotEqual(t, `\n`, strings.TrimSpace(node.Data), `页面正文不应显示字面量 \n`)
				}
			}
		})
	}
}
