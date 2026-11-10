package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newManualStore 建一个空库。每个测试一个独立文件，互不干扰。
func newManualStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "probe.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// manualFixture 造一条完整记录。调用方按需改字段。
func manualFixture(tier, model, imageName string, at int64) *ManualTest {
	return &ManualTest{
		TierID:        tier,
		Model:         model,
		ImageName:     imageName,
		ImageType:     "image/png",
		ImageSize:     1024,
		Conclusion:    "数学推理与官方表现一致",
		TestedOn:      "2026-11-05",
		PublicVisible: true,
		CreatedAt:     at,
		UpdatedAt:     at,
	}
}

func TestUpsertManualTest_ReturnsReplacedImageName(t *testing.T) {
	ctx := context.Background()
	st := newManualStore(t)

	// 首次写入没有旧图可替换。
	old, err := st.UpsertManualTest(ctx, manualFixture("tier1", "claude-opus-5-5", "aaaa1111.png", 1000))
	require.NoError(t, err)
	assert.Equal(t, "", old, "首次写入应返回空旧名")

	// 换扩展名重传：调用方要靠这个返回值去删旧文件。
	old, err = st.UpsertManualTest(ctx, manualFixture("tier1", "claude-opus-5-5", "aaaa1111.jpg", 2000))
	require.NoError(t, err)
	assert.Equal(t, "aaaa1111.png", old)

	// 同名重传仍返回该名字——调用方据此判断新旧相同、不必删。
	old, err = st.UpsertManualTest(ctx, manualFixture("tier1", "claude-opus-5-5", "aaaa1111.jpg", 3000))
	require.NoError(t, err)
	assert.Equal(t, "aaaa1111.jpg", old)

	// 主键去重：三次写入仍只有一行。
	all, err := st.AllManualTests(ctx)
	require.NoError(t, err)
	assert.Len(t, all, 1)
}

func TestUpsertManualTest_PreservesCreatedAt(t *testing.T) {
	// created_at 是「首次配置时间」，updated_at 是「最后更新」。
	// 覆盖 created_at 会让 Settings 表格里这两列永远相等。
	ctx := context.Background()
	st := newManualStore(t)

	_, err := st.UpsertManualTest(ctx, manualFixture("tier1", "claude-opus-5-5", "a.png", 1000))
	require.NoError(t, err)

	second := manualFixture("tier1", "claude-opus-5-5", "a.png", 5000)
	_, err = st.UpsertManualTest(ctx, second)
	require.NoError(t, err)

	got, err := st.ManualTestByCombo(ctx, "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, int64(1000), got.CreatedAt, "created_at 必须保持首次写入的值")
	assert.Equal(t, int64(5000), got.UpdatedAt)
}

func TestUpsertManualTest_RoundTripsAllFields(t *testing.T) {
	ctx := context.Background()
	st := newManualStore(t)

	want := manualFixture("tier1-g2", "anthropic/claude-opus-5-5", "bbbb2222.webp", 1700000000)
	want.ImageType = "image/webp"
	want.ImageSize = 2048
	want.PublicVisible = false
	_, err := st.UpsertManualTest(ctx, want)
	require.NoError(t, err)

	got, err := st.ManualTestByCombo(ctx, "tier1-g2", "anthropic/claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, *want, *got)
}

func TestUpdateManualTestMeta_NoRecord(t *testing.T) {
	ctx := context.Background()
	st := newManualStore(t)

	err := st.UpdateManualTestMeta(ctx, "tier1", "claude-opus-5-5", "新结论", "2026-11-05", true,
		ManualScoreUnset, 9000)
	assert.True(t, errors.Is(err, sql.ErrNoRows),
		"没有记录时必须可识别地失败，否则「只改结论」会静默无效，期望 sql.ErrNoRows，实际 %v", err)
}

func TestUpdateManualTestMeta_KeepsImageFields(t *testing.T) {
	ctx := context.Background()
	st := newManualStore(t)

	_, err := st.UpsertManualTest(ctx, manualFixture("tier1", "claude-opus-5-5", "cccc3333.png", 1000))
	require.NoError(t, err)

	require.NoError(t, st.UpdateManualTestMeta(ctx,
		"tier1", "claude-opus-5-5", "换了结论", "2026-10-01", false,
		ManualScoreUnset, 7000))

	got, err := st.ManualTestByCombo(ctx, "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	require.NotNil(t, got)

	assert.Equal(t, "换了结论", got.Conclusion)
	assert.Equal(t, "2026-10-01", got.TestedOn)
	assert.False(t, got.PublicVisible)
	assert.Equal(t, int64(7000), got.UpdatedAt)

	// 图片三件套不能被这条路径动到：它是「只改元数据」分支。
	assert.Equal(t, "cccc3333.png", got.ImageName)
	assert.Equal(t, "image/png", got.ImageType)
	assert.Equal(t, int64(1024), got.ImageSize)
	assert.Equal(t, int64(1000), got.CreatedAt)
}

func TestManualTestByCombo_NoRecordReturnsNilNil(t *testing.T) {
	ctx := context.Background()
	st := newManualStore(t)

	got, err := st.ManualTestByCombo(ctx, "tier1", "claude-opus-5-5")
	require.NoError(t, err, "「没配过」是绝对多数情况，不该走 error 分支")
	assert.Nil(t, got)
}

func TestDeleteManualTest_Idempotent(t *testing.T) {
	ctx := context.Background()
	st := newManualStore(t)

	name, err := st.DeleteManualTest(ctx, "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	assert.Equal(t, "", name, "删不存在的组合应是无操作")

	_, err = st.UpsertManualTest(ctx, manualFixture("tier1", "claude-opus-5-5", "dddd4444.png", 1000))
	require.NoError(t, err)

	// 返回值是调用方删文件的唯一依据。
	name, err = st.DeleteManualTest(ctx, "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	assert.Equal(t, "dddd4444.png", name)

	got, err := st.ManualTestByCombo(ctx, "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	assert.Nil(t, got)

	name, err = st.DeleteManualTest(ctx, "tier1", "claude-opus-5-5")
	require.NoError(t, err)
	assert.Equal(t, "", name)
}

func TestAllManualTests_OrderedByUpdatedAtDesc(t *testing.T) {
	ctx := context.Background()
	st := newManualStore(t)

	for _, tc := range []struct {
		model string
		at    int64
	}{
		{"model-old", 1000},
		{"model-new", 3000},
		{"model-mid", 2000},
	} {
		_, err := st.UpsertManualTest(ctx, manualFixture("tier1", tc.model, tc.model+".png", tc.at))
		require.NoError(t, err)
	}

	all, err := st.AllManualTests(ctx)
	require.NoError(t, err)
	require.Len(t, all, 3)

	// Settings 表格按「最后更新」倒序展示，最近动过的排在最前。
	got := []string{all[0].Model, all[1].Model, all[2].Model}
	assert.Equal(t, []string{"model-new", "model-mid", "model-old"}, got)
}

func TestAllManualTests_EmptyReturnsEmptySlice(t *testing.T) {
	ctx := context.Background()
	st := newManualStore(t)

	all, err := st.AllManualTests(ctx)
	require.NoError(t, err)
	assert.Empty(t, all)
}
