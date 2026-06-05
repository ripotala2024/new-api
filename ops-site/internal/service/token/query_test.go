// ops-site/internal/service/token/query_test.go
package token

import (
	"reflect"
	"testing"

	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
)

func ptrI(v int) *int       { return &v }
func ptrS(v string) *string { return &v }
func ptr64(v int64) *int64  { return &v }

func TestBuildSqlParams_AllNil(t *testing.T) {
	q := tokenhandler.TokenQueryParams{Page: 1, PageSize: 50}
	got := BuildSqlParams(q)
	want := map[string]any{
		"user_id":        nil,
		"username":       nil,
		"status":         nil,
		"quota_min":      nil,
		"quota_max":      nil,
		"created_after":  nil,
		"created_before": nil,
		"limit":          50,
		"offset":         0,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildSqlParams(empty) = %v, want %v", got, want)
	}
}

func TestBuildSqlParams_Combined(t *testing.T) {
	q := tokenhandler.TokenQueryParams{
		UserID:        ptrI(42),
		Username:      ptrS("alice"),
		Status:        ptrI(1),
		QuotaMin:      ptrI(100),
		QuotaMax:      ptrI(1000),
		CreatedAfter:  ptr64(1000),
		CreatedBefore: ptr64(2000),
		Page:          3,
		PageSize:      50,
	}
	got := BuildSqlParams(q)
	if got["user_id"] != 42 || got["username"] != "alice" || got["status"] != 1 {
		t.Errorf("base filters incorrect: %v", got)
	}
	if got["limit"] != 50 || got["offset"] != 100 {
		t.Errorf("pagination incorrect: limit=%v offset=%v", got["limit"], got["offset"])
	}
}
