package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBillCoverageConfirmationIsDistinctFromBusy(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{"retention gap", &service.BillCoverageWarning{RetainedFrom: 1752000000, IncompleteBefore: 1751990000}, "bill_partial_confirmation_required"},
		{"already running", model.ErrBillExportBusy, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			billError(ctx, tc.err)
			assert.Equal(t, http.StatusConflict, response.Code)
			var body struct {
				Success bool                        `json:"success"`
				Code    string                      `json:"code"`
				Data    service.BillCoverageWarning `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
			assert.False(t, body.Success)
			assert.Equal(t, tc.code, body.Code)
			if warning, ok := tc.err.(*service.BillCoverageWarning); ok {
				assert.Equal(t, *warning, body.Data)
			}
		})
	}
}

func TestBillDownloadIdentityBinding(t *testing.T) {
	ticket := billDownloadTicket{UserID: 7, Role: int64(common.RoleAdminUser), Username: "owner"}
	for _, tc := range []struct {
		name     string
		id, role int
		username string
		allowed  bool
	}{
		{"owner", 7, common.RoleAdminUser, "owner", true},
		{"other admin", 8, common.RoleAdminUser, "other", false},
		{"role changed", 7, common.RoleRootUser, "owner", false},
		{"demoted", 7, common.RoleCommonUser, "owner", false},
		{"renamed", 7, common.RoleAdminUser, "renamed", false},
		{"anonymous", 0, 0, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Set("id", tc.id)
			ctx.Set("role", tc.role)
			ctx.Set("username", tc.username)
			assert.Equal(t, tc.allowed, billDownloadIdentityMatches(ctx, ticket))
		})
	}
}
