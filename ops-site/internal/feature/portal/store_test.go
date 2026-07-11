package portal

import (
	"database/sql"
	"testing"

	_ "github.com/glebarez/go-sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestPortalStore(t *testing.T) *portalStore {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	return &portalStore{db: db}
}

func TestPortalStore_CRUDRoundTrip(t *testing.T) {
	s := newTestPortalStore(t)
	id, err := s.Create(SiteRow{Name: "A站", URL: "https://a.x", Icon: "🔗", Sort: 1})
	require.NoError(t, err)
	require.NotZero(t, id)

	list, err := s.List()
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "A站", list[0].Name)

	ok, err := s.Update(SiteRow{ID: id, Name: "A2", URL: "https://a2.x", Sort: 2})
	require.NoError(t, err)
	assert.True(t, ok)

	require.NoError(t, s.Delete(id))
	list, err = s.List()
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestPortalStore_UpdateMissingReturnsFalse(t *testing.T) {
	s := newTestPortalStore(t)
	ok, err := s.Update(SiteRow{ID: 9999, Name: "N", URL: "https://n.x"})
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestPortalStore_ListOrdersBySortThenID(t *testing.T) {
	s := newTestPortalStore(t)
	idB, err := s.Create(SiteRow{Name: "B", URL: "https://b.x", Sort: 2})
	require.NoError(t, err)
	idA, err := s.Create(SiteRow{Name: "A", URL: "https://a.x", Sort: 1})
	require.NoError(t, err)

	list, err := s.List()
	require.NoError(t, err)
	require.Len(t, list, 2)
	assert.Equal(t, idA, list[0].ID)
	assert.Equal(t, idB, list[1].ID)
}
