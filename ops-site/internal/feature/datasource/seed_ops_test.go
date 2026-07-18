package datasource

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

func TestSeedOps_EmptyCategory_SeedsAll(t *testing.T) {
	store := newLinkedTestStore(t)

	SeedOps(store, quietLogger())

	sites, err := store.ListLinked("ops")
	require.NoError(t, err)
	require.Len(t, sites, 5)

	// 按 sort,id 升序：首条=主站运维中心，末条=中国WAF。
	assert.Equal(t, "主站运维中心", sites[0].Name)
	assert.Equal(t, "https://kube.tokengateway.top", sites[0].URL)
	assert.Equal(t, "ops", sites[0].Category)
	assert.Equal(t, 1, sites[0].Sort)

	last := sites[4]
	assert.Equal(t, "中国WAF", last.Name)
	assert.Equal(t, "https://waf.yundingyun.net", last.URL)
	assert.Equal(t, 5, last.Sort)
}

// linked 与 ops 分属两类，SeedOps 不应受既有 linked 数据影响。
func TestSeedOps_LinkedExists_StillSeedsOps(t *testing.T) {
	store := newLinkedTestStore(t)
	_, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "某关联站", URL: "https://x.example", Sort: 1, Category: "linked"})
	require.NoError(t, err)

	SeedOps(store, quietLogger())

	ops, err := store.ListLinked("ops")
	require.NoError(t, err)
	require.Len(t, ops, 5)

	linked, err := store.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, linked, 1)
}

func TestSeedOps_NonEmptyCategory_Skips(t *testing.T) {
	store := newLinkedTestStore(t)
	_, err := store.CreateLinked(datasourcestore.LinkedSite{Name: "自定义运维", URL: "https://y.example", Sort: 1, Category: "ops"})
	require.NoError(t, err)

	SeedOps(store, quietLogger())

	sites, err := store.ListLinked("ops")
	require.NoError(t, err)
	require.Len(t, sites, 1)
	assert.Equal(t, "自定义运维", sites[0].Name)
}

func TestSeedOps_ExternalOverride(t *testing.T) {
	store := newLinkedTestStore(t)
	path := filepath.Join(t.TempDir(), "ops-seed.yaml")
	content := "sites:\n" +
		"  - { name: \"运维A\", url: \"https://a.example\", region: \"北京\", sort: 1 }\n"
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	t.Setenv("OPS_OPS_SEED", path)

	SeedOps(store, quietLogger())

	sites, err := store.ListLinked("ops")
	require.NoError(t, err)
	require.Len(t, sites, 1)
	assert.Equal(t, "运维A", sites[0].Name)
	assert.Equal(t, "ops", sites[0].Category)
}
