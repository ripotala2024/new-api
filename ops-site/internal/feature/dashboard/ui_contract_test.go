package dashboard

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIndexHTMLUsesMobileDashboardSectionsAndAlertCards(t *testing.T) {
	html := string(indexHTML)
	for _, marker := range []string{
		`id="dashViewTabs"`,
		`data-view="ranking"`,
		`data-view="overview"`,
		`data-view="alerts"`,
		`id="hc-channel-balance"`,
		`id="hc-user-balance"`,
		`id="alert-total"`,
		`/f/userbalance/api/watches?station=`,
	} {
		require.Contains(t, html, marker, "dashboard UI contract missing %s", marker)
	}
	for _, retired := range []string{
		`id="hc-ban-list"`,
		`id="hc-deg-list"`,
		`/f/logdegrade/api/events`,
	} {
		require.NotContains(t, html, retired, "dashboard UI still references retired content %s", retired)
	}
}
