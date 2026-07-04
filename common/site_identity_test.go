package common

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInitSiteIdentity_FromEnv(t *testing.T) {
	t.Setenv("SITE_NAME", "zy-cn")
	SiteName = ""
	initSiteIdentity()
	require.Equal(t, "zy-cn", SiteName)
}

func TestInitSiteIdentity_EmptyWhenUnset(t *testing.T) {
	os.Unsetenv("SITE_NAME")
	SiteName = ""
	initSiteIdentity()
	require.Equal(t, "", SiteName)
}
