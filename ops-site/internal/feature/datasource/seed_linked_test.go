package datasource

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// quietLogger 返回丢弃输出的 logger，避免测试噪声。
func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestSeedLinked_EmptyTable_SeedsAll(t *testing.T) {
	store := newLinkedTestStore(t)

	SeedLinked(store, quietLogger())

	sites, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, sites, 10)

	// 按 sort,id 升序：首条=灵妙业务站，末条=原北美号池<预下线>。
	assert.Equal(t, "NewAPI-灵妙业务站", sites[0].Name)
	assert.Equal(t, "https://api.lingmiaoai.com", sites[0].URL)
	assert.Equal(t, "", sites[0].Region)
	assert.Equal(t, 1, sites[0].Sort)

	last := sites[9]
	assert.Equal(t, "原北美号池<预下线>", last.Name)
	assert.Equal(t, "https://kiro.us.lingmiaoai.com", last.URL)
	assert.Equal(t, "弗吉尼亚", last.Region)
	assert.Equal(t, 10, last.Sort)
}

func TestSeedLinked_NonEmptyTable_Skips(t *testing.T) {
	store := newLinkedTestStore(t)
	_, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "自定义", URL: "https://x.example", Sort: 1, Category: "linked"})
	require.NoError(t, err)

	SeedLinked(store, quietLogger())

	sites, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, sites, 1)
	assert.Equal(t, "自定义", sites[0].Name)
}

func TestSeedLinked_ExternalOverride(t *testing.T) {
	store := newLinkedTestStore(t)
	path := filepath.Join(t.TempDir(), "seed.yaml")
	content := "sites:\n" +
		"  - { name: \"A站\", url: \"https://a.example\", region: \"北京\", sort: 1 }\n" +
		"  - { name: \"B站\", url: \"https://b.example\", region: \"\", sort: 2 }\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	t.Setenv("OPS_LINKED_SEED", path)

	SeedLinked(store, quietLogger())

	sites, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, sites, 2)
	assert.Equal(t, "A站", sites[0].Name)
	assert.Equal(t, "北京", sites[0].Region)
	assert.Equal(t, "B站", sites[1].Name)
}

func TestSeedLinked_ExternalUnreadable_FallsBackToEmbedded(t *testing.T) {
	store := newLinkedTestStore(t)
	t.Setenv("OPS_LINKED_SEED", filepath.Join(t.TempDir(), "does-not-exist.yaml"))

	SeedLinked(store, quietLogger())

	sites, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, sites, 10)
}

func TestSeedLinked_InvalidYAML_NoPanic(t *testing.T) {
	store := newLinkedTestStore(t)
	path := filepath.Join(t.TempDir(), "bad.yaml")
	require.NoError(t, os.WriteFile(path, []byte("sites: [ this is : not valid : yaml"), 0o600))
	t.Setenv("OPS_LINKED_SEED", path)

	require.NotPanics(t, func() { SeedLinked(store, quietLogger()) })

	sites, err := store.ListLinked("linked")
	require.NoError(t, err)
	assert.Empty(t, sites)
}
