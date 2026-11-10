package manualimg

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSource 替掉 store，让补生成的分支能单独验。
type fakeSource struct {
	rows [][3]string
	err  error
}

func (f fakeSource) ManualTestImageNames(context.Context) ([][3]string, error) {
	return f.rows, f.err
}

// quietLogger 丢掉日志输出，但仍保留一份供断言「失败有没有被记下来」。
func quietLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

func backfillStore(t *testing.T) *Store {
	t.Helper()
	return New(filepath.Join(t.TempDir(), "manual-tests"))
}

func TestBackfill_GeneratesMissingThumb(t *testing.T) {
	s := backfillStore(t)
	name, _, err := s.Save("tier1", "claude-opus-5-5", pngBytes(t))
	require.NoError(t, err)

	// Save 只落原图，这正是缩略图上线前的状态：原图在，缩略图不在。
	require.False(t, s.Exists(ThumbName("tier1", "claude-opus-5-5")))

	logger, _ := quietLogger()
	made := s.Backfill(context.Background(),
		fakeSource{rows: [][3]string{{"tier1", "claude-opus-5-5", name}}}, logger)

	assert.Equal(t, 1, made)
	assert.True(t, s.Exists(ThumbName("tier1", "claude-opus-5-5")),
		"旧截图必须被补上缩略图，否则卡面永远不出图且管理员没有重新生成入口")
}

// 稳定态下每次启动都会跑一遍，必须是纯 stat、不重写文件。
func TestBackfill_SkipsExistingThumb(t *testing.T) {
	s := backfillStore(t)
	data := pngBytes(t)
	name, _, err := s.Save("tier1", "claude-opus-5-5", data)
	require.NoError(t, err)
	// Save 只落原图，缩略图由调用方单独生成（上传路径里是 handler 做的）。
	_, err = s.SaveThumb("tier1", "claude-opus-5-5", data)
	require.NoError(t, err)

	thumb := ThumbName("tier1", "claude-opus-5-5")
	require.True(t, s.Exists(thumb))
	before := readFileBytes(t, s, thumb)

	logger, _ := quietLogger()
	made := s.Backfill(context.Background(),
		fakeSource{rows: [][3]string{{"tier1", "claude-opus-5-5", name}}}, logger)

	assert.Equal(t, 0, made, "已有缩略图不该被重复生成")
	assert.Equal(t, before, readFileBytes(t, s, thumb))
}

func TestBackfill_SkipsMissingOriginal(t *testing.T) {
	s := backfillStore(t)
	// 库里有记录、文件丢了。页面对此已有「图片文件缺失」状态。
	logger, _ := quietLogger()
	made := s.Backfill(context.Background(),
		fakeSource{rows: [][3]string{{"tier1", "claude-opus-5-5", "deadbeef00000000.png"}}},
		logger)

	assert.Equal(t, 0, made)
	assert.False(t, s.Exists(ThumbName("tier1", "claude-opus-5-5")))
}

// 一条坏记录不能让后面的都补不上——否则一张损坏的历史截图会永久
// 挡住其他所有组合的缩略图。
func TestBackfill_ContinuesAfterFailure(t *testing.T) {
	s := backfillStore(t)

	// 写一个内容不是合法图片的文件，解码必然失败。
	require.NoError(t, s.writeAtomic("aaaa000000000000.png", []byte("not an image")))

	good, _, err := s.Save("tier2", "claude-sonnet-5-5", pngBytes(t))
	require.NoError(t, err)

	logger, logs := quietLogger()
	made := s.Backfill(context.Background(), fakeSource{rows: [][3]string{
		{"tier1", "claude-opus-5-5", "aaaa000000000000.png"},
		{"tier2", "claude-sonnet-5-5", good},
	}}, logger)

	assert.Equal(t, 1, made, "坏的那条跳过，好的那条照补")
	assert.True(t, s.Exists(ThumbName("tier2", "claude-sonnet-5-5")))
	assert.Contains(t, logs.String(), "补生成缩略图失败",
		"失败必须留下日志，否则没人知道哪条没补上")
}

// 读库失败不能让服务起不来。
func TestBackfill_SurvivesSourceError(t *testing.T) {
	s := backfillStore(t)
	logger, logs := quietLogger()

	made := s.Backfill(context.Background(),
		fakeSource{err: errors.New("库挂了")}, logger)

	assert.Equal(t, 0, made)
	assert.Contains(t, logs.String(), "跳过缩略图补生成")
}

func TestBackfill_IgnoresEmptyImageName(t *testing.T) {
	s := backfillStore(t)
	logger, _ := quietLogger()

	made := s.Backfill(context.Background(),
		fakeSource{rows: [][3]string{{"tier1", "claude-opus-5-5", ""}}}, logger)

	assert.Equal(t, 0, made)
}

func readFileBytes(t *testing.T, s *Store, name string) []byte {
	t.Helper()
	f, _, err := s.Open(name)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	require.NoError(t, err)
	return b
}
