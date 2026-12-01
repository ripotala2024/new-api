package mirror

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Portal shows this value so operators can match the running build to
// the image tag it was built from.
func TestStatusReportsBuildVersion(t *testing.T) {
	dataDir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	srv := startCustomerAPIServer(t, t.TempDir(), dataDir, customerAPITestEnv())
	srv.opt.Version = "v0.1.1"

	w := callCustomerAPIServer(srv, http.MethodGet, "/api/analytics/v1/status", "")
	require.Equal(t, http.StatusOK, w.Code, "%s", w.Body.String())
	var status struct {
		Version string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
	assert.Equal(t, "v0.1.1", status.Version)
}
