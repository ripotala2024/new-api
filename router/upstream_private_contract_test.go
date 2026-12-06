package router

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Inspect the actual Gin route registry, including table-driven routes.
// This is a registration contract, not an authorization or handler test.
func TestUpstreamPrivateRouteContract(t *testing.T) {
	_, engine := newUsagePATRouteFixture(t)
	registered := make(map[string]bool)
	for _, route := range engine.Routes() {
		registered[route.Method+" "+route.Path] = true
	}
	for _, route := range []string{
		"POST /api/sql/exec",
		"POST /api/sql/query",
		"GET /api/sql/templates",
		"POST /api/sql/templates",
		"GET /api/sql/templates/:name",
		"PUT /api/sql/templates/:name",
		"DELETE /api/sql/templates/:name",
		"PATCH /api/sql/templates/:name/toggle",
		"POST /api/log/batch",
		"GET /api/log/",
		"DELETE /api/log/",
		"GET /api/log/stat",
		"GET /api/log/usage_by_request_id",
		"GET /api/log/export/csv",
		"GET /api/log/usage_backfill/failed",
		"POST /api/log/usage_backfill/reconcile",
		"POST /api/log/usage_adjustment",
		"GET /api/token/all",
		"GET /api/token/all/search",
		"PUT /api/token/all",
		"POST /api/token/all/:id/quota",
		"DELETE /api/token/all/:id",
		"POST /api/token/all/:id/key",
		"POST /api/token/all/batch/keys",
		"GET /api/user/:id/groups",
		"GET /api/channel/",
		"GET /api/channel/:id",
		"POST /api/channel/:id/status",
		"GET /api/option/",
		"PUT /api/option/",
		"POST /api/analytics/embed/grant",
		"GET /api/analytics/auth/self-ranking",
		"GET /api/bill/exports",
		"POST /api/bill/exports",
		"GET /api/bill/exports/:id",
		"POST /api/bill/exports/:id/:action",
		"POST /api/bill/exports/:id/download-ticket",
		"GET /api/bill/download/:ticket",
		"GET /api/user/self",
		"GET /api/data/self",
		"GET /api/status",
		"GET /api/pricing",
	} {
		assert.True(t, registered[route], "required route not registered: %s", route)
	}
}
