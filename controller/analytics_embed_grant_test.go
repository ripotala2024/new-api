package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAnalyticsEmbedGrantPATCutover(t *testing.T) {
	user, legacy := setupAccessTokenAudit(t)
	require.NoError(t, model.DB.AutoMigrate(&model.AnalyticsEmbedGrant{}))
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleRootUser).Error)
	setLegacyAccessTokenRetireAt(t, time.Now().Add(-time.Hour).Unix())
	t.Cleanup(func() { setLegacyAccessTokenRetireAt(t, time.Now().Add(time.Hour).Unix()) })

	reader, readerToken := createScopedAccessToken(t, user.Id, 0, "log:read")
	writer, _ := createScopedAccessToken(t, user.Id, 0, "log:read", "billing:write")
	opsReader, _ := createScopedAccessToken(t, user.Id, 0, "log:read", "ops:read")
	opsWriter, _ := createScopedAccessToken(t, user.Id, 0, "log:read", "ops:write")
	unscoped, _ := createScopedAccessToken(t, user.Id, 0, "profile:read")
	expired, _ := createScopedAccessToken(t, user.Id, time.Now().Add(-time.Minute).Unix(), "log:read")
	revoked, revokedToken := createScopedAccessToken(t, user.Id, 0, "log:read")
	_, err := model.DeleteUserAccessToken(user.Id, revokedToken.Id)
	require.NoError(t, err)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/analytics/embed/grant", middleware.AdminAuth(), IssueAnalyticsEmbedGrant)
	call := func(raw, uid, page string, write bool) *httptest.ResponseRecorder {
		t.Helper()
		parent := "https://ops.example.test"
		if page == "trace-lookup" {
			parent = analyticsTraceGrantParent
		}
		body, err := json.Marshal(analyticsEmbedGrantRequest{Page: page, Parent: parent, BillWrite: write})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/analytics/embed/grant", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+raw)
		req.Header.Set("New-Api-User", uid)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	uid := strconv.Itoa(user.Id)
	for _, tc := range []struct {
		name, raw, userID, page string
		write                   bool
		status                  int
	}{
		{"reader overview", reader, uid, "overview", false, 200},
		{"reader logs", reader, uid, "logs", false, 200},
		{"reader trace lookup", reader, uid, "trace-lookup", false, 200},
		{"trace is never writable", writer, uid, "trace-lookup", true, 400},
		{"profile token cannot trace", unscoped, uid, "trace-lookup", false, 403},
		{"reader rank", reader, uid, "rank", false, 200},
		{"reader bills", reader, uid, "bills", false, 200},
		{"root read PAT cannot write", reader, uid, "bills", true, 403},
		{"writer may write", writer, uid, "bills", true, 200},
		{"writer may request readonly", writer, uid, "bills", false, 200},
		{"write flag cannot change page", writer, uid, "logs", true, 400},
		{"unknown page", reader, uid, "settings", false, 400},
		{"root overview requires ops read", reader, uid, "error-overview", false, 403},
		{"root overview with ops read", opsReader, uid, "error-overview", false, 200},
		{"ops read cannot govern", opsReader, uid, "error-governance", false, 403},
		{"root governance", opsWriter, uid, "error-governance", false, 200},
		{"root alert delivery", opsWriter, uid, "error-alert-delivery", false, 200},
		{"wrong UID", reader, strconv.Itoa(user.Id+1), "overview", false, 403},
		{"missing UID", reader, "", "overview", false, 403},
		{"wrong scope", unscoped, uid, "overview", false, 403},
		{"expired PAT", expired, uid, "overview", false, 401},
		{"revoked PAT", revoked, uid, "overview", false, 401},
		{"retired legacy", legacy, uid, "overview", false, 401},
		{"relay credential", "sk-fixture-not-a-dashboard-pat", uid, "overview", false, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after int64
			require.NoError(t, model.DB.Model(&model.AnalyticsEmbedGrant{}).Count(&before).Error)
			rec := call(tc.raw, tc.userID, tc.page, tc.write)
			require.Equal(t, tc.status, rec.Code, tc.name)
			require.NoError(t, model.DB.Model(&model.AnalyticsEmbedGrant{}).Count(&after).Error)
			if tc.status != 200 {
				assert.Equal(t, before, after, "denied request must not mint receipt")
				return
			}
			assert.Equal(t, before+1, after)
			assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
			var result struct {
				Success bool `json:"success"`
				Data struct { Grant string `json:"grant"` } `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
			require.True(t, result.Success)
			require.True(t, strings.HasPrefix(result.Data.Grant, "aeg_") && len(result.Data.Grant)==68)
			var grant model.AnalyticsEmbedGrant
			require.NoError(t, model.DB.First(&grant, "hash = ?", model.AnalyticsEmbedGrantHash(result.Data.Grant)).Error)
			assert.Equal(t, user.Id, grant.UserID)
			assert.Equal(t, model.AccessTokenFingerprint(tc.raw), grant.TokenRef)
			assert.Equal(t, tc.page, grant.Page)
			assert.Equal(t, tc.write, grant.BillWrite)
			parent := "https://ops.example.test"
			if tc.page == "trace-lookup" {
				parent = analyticsTraceGrantParent
			}
			assert.Equal(t, parent, grant.Parent)
			assert.True(t, grant.ExpiresAt > time.Now().Unix() && grant.ExpiresAt <= time.Now().Unix()+60)
			assert.NotEqual(t, result.Data.Grant, grant.Hash)
			assert.NotContains(t, rec.Body.String(), tc.raw)
		})
	}
	// The trace purpose is not a generic iframe parent.
	req := httptest.NewRequest(http.MethodPost, "/api/analytics/embed/grant", strings.NewReader(
		`{"page":"trace-lookup","parent_origin":"https://ops.example.test"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+reader)
	req.Header.Set("New-Api-User", uid)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, 400, rec.Code)

	// Scope revocation and live role changes take effect on the next request.
	_, err = model.UpdateUserAccessToken(user.Id, readerToken.Id, "revoked scope", []string{"profile:read"})
	require.NoError(t, err)
	require.Equal(t, 403, call(reader, uid, "overview", false).Code)
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleAdminUser).Error)
	require.Equal(t, 403, call(opsWriter, uid, "error-governance", false).Code)
	require.Equal(t, 200, call(writer, uid, "bills", true).Code)
	require.NoError(t, model.DB.Model(user).Update("status", common.UserStatusDisabled).Error)
	require.Equal(t, 401, call(writer, uid, "bills", true).Code)

	require.NoError(t, model.DeleteExpiredAnalyticsEmbedGrants(time.Now().Add(time.Minute*2).Unix()))
	var remaining int64
	require.NoError(t, model.DB.Model(&model.AnalyticsEmbedGrant{}).Count(&remaining).Error)
	assert.Zero(t, remaining)
}
