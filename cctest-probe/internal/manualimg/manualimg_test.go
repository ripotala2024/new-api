package manualimg

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// onePixel 是编码用的最小图像。
func onePixel() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 1, G: 2, B: 3, A: 255})
	return img
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, onePixel()))
	return buf.Bytes()
}

func jpegBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, onePixel(), nil))
	return buf.Bytes()
}

func gifBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, gif.Encode(&buf, onePixel(), nil))
	return buf.Bytes()
}

// webpBytes 构造一段能被嗅探为 image/webp 的字节。
//
// 标准库没有 webp 编码器，故手工拼 RIFF 容器头。net/http 的嗅探表对 webp 的
// 匹配式是 "RIFF????WEBPVP"（4 字节 size 段通配），所以要让 DetectContentType
// 认出来，前 14 个字节必须是 RIFF + 任意 4 字节 + "WEBPVP"。
// 后面补的字节只是让它看起来像个真文件，不参与判定。
func webpBytes() []byte {
	out := []byte("RIFF")
	out = append(out, 0x1a, 0x00, 0x00, 0x00) // 容器长度，嗅探时被通配
	out = append(out, []byte("WEBPVP8 ")...)
	return append(out, make([]byte, 16)...)
}

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "manual-tests")
	return New(dir), dir
}

// readBack 读出一张已存的图。
func readBack(t *testing.T, s *Store, name string) []byte {
	t.Helper()
	f, _, err := s.Open(name)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	require.NoError(t, err)
	return data
}

func TestSave_PNGRoundTrip(t *testing.T) {
	s, _ := newTestStore(t)
	want := pngBytes(t)

	name, mime, err := s.Save("tier1", "claude-opus-5-5", want)
	require.NoError(t, err)
	assert.Equal(t, "image/png", mime)
	assert.True(t, strings.HasSuffix(name, ".png"), "文件名应以 .png 结尾，实际 %q", name)

	assert.Equal(t, want, readBack(t, s, name))
}

// TestSave_SniffsTypeFromContent 验类型与扩展名都由字节内容决定。
//
// 这一层拿不到调用方声称的文件名与 Content-Type（签名里就没有），所以
// 「不信任声称值」那条要在 httpapi 层测——见
// TestManualTestSave_RejectsNonImage，它会送一个谎报 .png 的脚本。
func TestSave_SniffsTypeFromContent(t *testing.T) {
	for _, tc := range []struct {
		name     string
		data     []byte
		wantMIME string
		wantExt  string
	}{
		{"png", pngBytes(t), "image/png", ".png"},
		{"jpeg", jpegBytes(t), "image/jpeg", ".jpg"},
		{"webp", webpBytes(), "image/webp", ".webp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			got, mime, err := s.Save("tier1", "m", tc.data)
			require.NoError(t, err)
			assert.Equal(t, tc.wantMIME, mime)
			assert.Equal(t, tc.wantExt, filepath.Ext(got))
		})
	}
}

func TestSave_RejectsNonImage(t *testing.T) {
	s, dir := newTestStore(t)

	_, _, err := s.Save("tier1", "claude-opus-5-5", []byte("#!/bin/sh\necho hi"))
	assert.True(t, errors.Is(err, ErrUnsupportedType),
		"期望 ErrUnsupportedType，实际 %v", err)

	// 被拒的上传不能留下任何痕迹，临时文件也算。
	entries, readErr := os.ReadDir(dir)
	if readErr == nil {
		assert.Empty(t, entries, "拒绝后目录必须为空")
	}
}

func TestSave_RejectsGIF(t *testing.T) {
	// gif 是 DetectContentType 认得、但我们不允许的类型。
	// 这条防止实现写成「只要 image/ 前缀就放行」。
	s, dir := newTestStore(t)

	_, _, err := s.Save("tier1", "claude-opus-5-5", gifBytes(t))
	assert.True(t, errors.Is(err, ErrUnsupportedType),
		"gif 必须被拒，实际 %v", err)

	entries, readErr := os.ReadDir(dir)
	if readErr == nil {
		assert.Empty(t, entries)
	}
}

func TestSaveNameIsStableAndSeparated(t *testing.T) {
	s, _ := newTestStore(t)
	data := pngBytes(t)

	first, _, err := s.Save("tier1", "claude-opus-5-5", data)
	require.NoError(t, err)
	again, _, err := s.Save("tier1", "claude-opus-5-5", data)
	require.NoError(t, err)
	assert.Equal(t, first, again, "同组合必须得到同一个文件名")

	// \x00 分隔符的回归：直接拼接会让这两组撞到同一个文件。
	ab, _, err := s.Save("ab", "c", data)
	require.NoError(t, err)
	a, _, err := s.Save("a", "bc", data)
	require.NoError(t, err)
	assert.NotEqual(t, ab, a, `("ab","c") 与 ("a","bc") 必须得到不同文件名`)
}

func TestSave_ReplacesInPlaceForSameExt(t *testing.T) {
	s, dir := newTestStore(t)

	first := pngBytes(t)
	name1, _, err := s.Save("tier1", "claude-opus-5-5", first)
	require.NoError(t, err)

	// 换一张内容不同、类型相同的图。
	second := append(pngBytes(t), make([]byte, 8)...)
	name2, _, err := s.Save("tier1", "claude-opus-5-5", second)
	require.NoError(t, err)

	assert.Equal(t, name1, name2)
	assert.Equal(t, second, readBack(t, s, name2), "应读到第二次的内容")

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "同名替换不该留下第二个文件")
}

func TestSave_LeavesNoTempFileOnSuccess(t *testing.T) {
	s, dir := newTestStore(t)

	_, _, err := s.Save("tier1", "claude-opus-5-5", pngBytes(t))
	require.NoError(t, err)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, e := range entries {
		assert.False(t, strings.HasPrefix(e.Name(), ".tmp-"),
			"残留临时文件 %q", e.Name())
	}
}

func TestSave_UnwritableDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的 Chmod 语义不同，无法用权限位模拟只读目录")
	}
	if os.Geteuid() == 0 {
		t.Skip("root 绕过权限检查，这个场景测不出来")
	}

	// 模拟只读挂卷：目录存在但写不进去。
	dir := filepath.Join(t.TempDir(), "manual-tests")
	require.NoError(t, os.MkdirAll(dir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	s := New(dir)
	_, _, err := s.Save("tier1", "claude-opus-5-5", pngBytes(t))
	require.Error(t, err, "只读目录必须报错，不能静默丢图")
	assert.False(t, errors.Is(err, ErrUnsupportedType),
		"这是文件系统错误，不该被归成类型错误：%v", err)
}

// TestSave_DirPathOccupiedByFile 与上面同一件事，但不靠权限位。
//
// 上面那条在 root 下会 skip，而容器里的 go test 正是 root 跑的——
// 也就是 docker build --target test 从来没验过「落盘失败必须报错」。
// 把目录路径占成普通文件，MkdirAll 拿 ENOTDIR，任何身份下都成立。
func TestSave_DirPathOccupiedByFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manual-tests")
	require.NoError(t, os.WriteFile(path, []byte("占位"), 0o600))

	s := New(path)
	_, _, err := s.Save("tier1", "claude-opus-5-5", pngBytes(t))
	require.Error(t, err, "落盘失败必须报错，不能静默丢图")
	assert.False(t, errors.Is(err, ErrUnsupportedType),
		"这是文件系统错误，不该被归成类型错误：%v", err)
}

func TestOpen_MissingFile(t *testing.T) {
	s, _ := newTestStore(t)

	_, _, err := s.Open("nonexistent.png")
	assert.True(t, errors.Is(err, fs.ErrNotExist),
		"调用方靠这个判定回 404，期望 fs.ErrNotExist，实际 %v", err)
}

func TestOpen_RejectsPathTraversal(t *testing.T) {
	// 纵深防御：name 来自库，但库里的值终究是上传时写进去的。
	s, _ := newTestStore(t)

	for _, name := range []string{"../probe.db", "sub/a.png", "/etc/passwd"} {
		t.Run(name, func(t *testing.T) {
			_, _, err := s.Open(name)
			require.Error(t, err)
		})
	}
}

func TestRemove_Idempotent(t *testing.T) {
	s, _ := newTestStore(t)

	assert.NoError(t, s.Remove("nonexistent.png"), "删不存在的文件应是无操作")

	name, _, err := s.Save("tier1", "claude-opus-5-5", pngBytes(t))
	require.NoError(t, err)
	require.NoError(t, s.Remove(name))

	_, _, err = s.Open(name)
	assert.True(t, errors.Is(err, fs.ErrNotExist))

	assert.NoError(t, s.Remove(name))
}
