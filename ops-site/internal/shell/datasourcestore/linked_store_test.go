package datasourcestore

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLinkedCRUD(t *testing.T) {
	s := newTestStore(t)
	id, err := s.CreateLinked(LinkedSite{Name: "grafana", URL: "https://g.com", Sort: 1})
	require.NoError(t, err)
	require.Positive(t, id)
	list, err := s.ListLinked()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "grafana", list[0].Name)

	ok, err := s.UpdateLinked(LinkedSite{ID: id, Name: "graf2", URL: "https://g2.com"})
	require.NoError(t, err)
	assert.True(t, ok)
	require.NoError(t, s.DeleteLinked(id))
	list, err = s.ListLinked()
	require.NoError(t, err)
	assert.Empty(t, list)
}
