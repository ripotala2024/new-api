package manualimg

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// solid 造一张指定尺寸的纯色图，用来验裁剪的几何而不关心内容。
func solid(w, h int) image.Image {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.Set(x, y, color.RGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	return im
}

func TestFocalCrop_CropsLargeImageToCardAspect(t *testing.T) {
	out := focalCrop(solid(2096, 1306))
	b := out.Bounds()

	assert.Less(t, b.Dx(), 2096, "大图应当被裁窄，否则分数环缩到卡面上看不清")
	// 宽高比跟上卡面的框，允许 1px 的取整误差。
	ratio := float64(b.Dx()) / float64(b.Dy())
	assert.InDelta(t, cropAspect, ratio, 0.05)
}

func TestFocalCrop_AnchorsToTopLeft(t *testing.T) {
	w, h := 2096, 1306
	out := focalCrop(solid(w, h))
	b := out.Bounds()

	// 分数环在原图左上，裁剪框必须包住它（实测环心在 19% x / 37% y）。
	ringX, ringY := int(float64(w)*0.19), int(float64(h)*0.37)
	assert.LessOrEqual(t, b.Min.X, ringX)
	assert.GreaterOrEqual(t, b.Max.X, ringX)
	assert.LessOrEqual(t, b.Min.Y, ringY)
	assert.GreaterOrEqual(t, b.Max.Y, ringY)
}

func TestFocalCrop_LeavesSmallImageAlone(t *testing.T) {
	// 小图没有「缩到看不清」的问题，裁了只会丢上下文。
	src := solid(400, 300)
	out := focalCrop(src)
	assert.Equal(t, src.Bounds(), out.Bounds())
}

func TestFocalCrop_StaysInBoundsOnTallImage(t *testing.T) {
	// 长截图：裁剪框按比例算出的起点可能越过下边界，必须夹回去。
	src := solid(900, 6000)
	out := focalCrop(src)
	assert.True(t, out.Bounds().In(src.Bounds()), "裁剪框越界了: %v", out.Bounds())
	assert.False(t, out.Bounds().Empty())
}

func TestFocalCrop_StaysInBoundsOnWideShortImage(t *testing.T) {
	// 很宽很矮：按宽度算出的裁剪高度会超过原图高。
	src := solid(3000, 200)
	out := focalCrop(src)
	assert.True(t, out.Bounds().In(src.Bounds()), "裁剪框越界了: %v", out.Bounds())
	assert.False(t, out.Bounds().Empty())
}

func TestFocalCrop_FallsBackWhenSubImageUnavailable(t *testing.T) {
	// 解码器换成不实现 SubImage 的类型时要原样返回，而不是 panic。
	src := noSubImage{solid(2096, 1306)}
	out := focalCrop(src)
	assert.Equal(t, src.Bounds(), out.Bounds())
}

// noSubImage 包一层，藏掉底层类型的 SubImage 方法。
type noSubImage struct{ image.Image }

func bytesReader(b []byte) *bytes.Reader { return bytes.NewReader(b) }

func TestScaleToJPEG_EncodesCroppedSubImage(t *testing.T) {
	// SubImage 的 Bounds().Min 非零，缩放时若按 (0,0) 取源会画歪或报错。
	cropped := focalCrop(solid(2096, 1306))
	require.NotEqual(t, image.Point{}, cropped.Bounds().Min)

	out, err := scaleToJPEG(cropped, ThumbWidth)
	require.NoError(t, err)
	assert.NotEmpty(t, out)

	decoded, _, err := image.Decode(bytesReader(out))
	require.NoError(t, err)
	assert.Equal(t, ThumbWidth, decoded.Bounds().Dx())
}

// 裁剪规则改动后要重新生成缩略图，而那时原图与库里的 updated_at 都没变。
// 缓存键必须跟着缩略图文件自己走，否则 URL 不变 + immutable 响应头
// 会让浏览器永远不回源，用户只能看到旧裁剪的图。
func TestThumbVersion_ChangesWhenThumbRewritten(t *testing.T) {
	s := backfillStore(t)
	data := pngBytes(t)
	_, err := s.SaveThumb("tier1", "claude-opus-5-5", data)
	require.NoError(t, err)

	first := s.ThumbVersion("tier1", "claude-opus-5-5")
	require.NotEqual(t, "0", first)

	// 换一张内容不同、尺寸也不同的图重写缩略图。
	_, err = s.SaveThumb("tier1", "claude-opus-5-5", solidPNG(t, 800, 500))
	require.NoError(t, err)

	assert.NotEqual(t, first, s.ThumbVersion("tier1", "claude-opus-5-5"),
		"缩略图被重写后缓存键必须变，否则带 immutable 的响应会让浏览器永不回源")
}

func TestThumbVersion_MissingFileIsStable(t *testing.T) {
	s := backfillStore(t)
	assert.Equal(t, "0", s.ThumbVersion("tier1", "nope"))
}

// solidPNG 造一张指定尺寸的 PNG，用于「换一张不同的图」。
func solidPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, solid(w, h)))
	return buf.Bytes()
}
