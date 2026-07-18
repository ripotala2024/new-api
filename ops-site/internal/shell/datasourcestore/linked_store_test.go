package datasourcestore

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLinkedCRUD(t *testing.T) {
	s := newTestStore(t)
	id, err := s.CreateLinked(LinkedSite{Name: "grafana", URL: "https://g.com", Sort: 1, Category: "linked"})
	require.NoError(t, err)
	require.Positive(t, id)
	list, err := s.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "grafana", list[0].Name)

	ok, err := s.UpdateLinked(LinkedSite{ID: id, Name: "graf2", URL: "https://g2.com", Category: "linked"})
	require.NoError(t, err)
	assert.True(t, ok)
	require.NoError(t, s.DeleteLinked(id))
	list, err = s.ListLinked("linked")
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestLinkedEnabledRoundTrip(t *testing.T) {
	s := newTestStore(t)
	// 新建上线站点
	id, err := s.CreateLinked(LinkedSite{Name: "up", URL: "http://u", Enabled: true, Sort: 1, Category: "linked"})
	require.NoError(t, err)
	got, found, err := s.GetLinked(id)
	require.NoError(t, err)
	require.True(t, found)
	assert.True(t, got.Enabled)

	// 更新为下线
	ok, err := s.UpdateLinked(LinkedSite{ID: id, Name: "up", URL: "http://u", Enabled: false, Category: "linked"})
	require.NoError(t, err)
	require.True(t, ok)
	got, _, err = s.GetLinked(id)
	require.NoError(t, err)
	assert.False(t, got.Enabled)

	// List 也带回 Enabled
	list, err := s.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.False(t, list[0].Enabled)
}
