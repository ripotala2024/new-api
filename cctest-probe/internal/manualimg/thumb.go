package manualimg

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"

	// x/image/draw 是 image/draw 的超集：它额外提供 Scale 与各档重采样核，
	// 而标准库的 draw 没有任何缩放能力。Draw/Src/Over 这些标准库符号
	// 它也一并转发，故只 import 这一个。
	xdraw "golang.org/x/image/draw"

	// 注册解码器。只 import 不直接引用，故用 _。
	//
	// webp 要额外依赖 x/image：标准库不认这个格式，而上传端允许它。
	// 缺这个 import 会让 WebP 原图落盘成功但缩略图生成失败——
	// 而那条路径只有传真 WebP 才能覆盖到。
	//
	// png 与 jpeg 的解码器由 image/jpeg 的 import 带进来一半（jpeg），
	// png 必须显式注册，否则 PNG 截图会在 image.Decode 处报
	// "unknown format"——而 PNG 正是长截图最常见的格式。
	_ "image/png"

	_ "golang.org/x/image/webp"
)

// ThumbWidth 是缩略图的目标宽度。
//
// 320 是按卡片实际渲染宽度（约 360 CSS px）取的，2x 屏下略有软化但
// 可接受——点击看原图才是主路径。再大一档（640）会让一屏 9 张卡的
// 总字节数翻四倍，而缩略图存在的理由正是压掉这部分流量。
const ThumbWidth = 320

// 焦点裁剪。缩略图取原图左上这一块，而不是整张缩下来。
//
// 为什么要裁：整张 2096x1306 的报告页塞进 108px 宽的卡面框里是 19 倍
// 缩小，分数环只剩 25px，圆环和百分比糊成一团色块——那块位置等于没有
// 信息。裁到左上角后同样的框里环有 60px 上下，一眼能看出「满分」还是
// 「缺了一块」，要看明细点开弹窗就是了。
//
// 为什么锚在左上：这批截图是 cctest 报告页，总分环固定在左上，右侧是
// 逐项列表（缩到任何尺寸都读不出来）。这是对**当前这类截图**的假设，
// 不是通用的显著性检测——换一种版式的截图就该回来调这几个常数，或者
// 给上传表单加一个焦点选择。
//
// 为什么不在 CSS 里裁：卡面拿到的是 320px 宽的缩略图，在前端放大裁切
// 等于把 80px 的内容拉到 108px，越裁越糊。从原图裁才有像素可用。
const (
	// 裁剪宽度占原图宽度的比例。0.42 下分数环在框里约 60px，
	// 再小会把环旁边的标题切掉，让人认不出这是什么页面。
	cropWidthFrac = 0.42
	// 裁剪区左上角的偏移比例。x 留一点边避免贴死左边框；
	// y 跳过报告页顶部的站点标题栏那条，它在缩略图里只是一条灰边。
	cropLeftFrac = 0.02
	cropTopFrac  = 0.16
	// 裁剪框的宽高比，与卡面上的框一致（108x68），避免二次裁切。
	cropAspect = 108.0 / 68.0
	// 原图小于这个宽度就不裁：小图本来就没有「缩到看不清」的问题，
	// 再裁只会丢掉上下文。
	cropMinWidth = 600
)

// thumbQuality 是缩略图的 JPEG 质量。
//
// 75 在 320px 宽上几乎看不出压缩痕迹，而文件大小约为 90 的一半。
const thumbQuality = 75

// thumbSuffix 加在主干与扩展名之间，区分缩略图与原图。
//
// 与原图同目录而非单开一层：Remove 清理时按同一个主干推导名字，
// 分目录要多维护一条路径拼接，而两者的生命周期完全一致。
const thumbSuffix = ".thumb"

// thumbExt 是缩略图一律采用的格式。
//
// 统一成 JPEG 而不跟随原图：PNG 截图（长图里最常见）压不动，
// 同样 320px 宽的 PNG 往往比 JPEG 大 3-5 倍，而缩略图不需要无损。
// 代价是带透明通道的原图会在缩略图里把透明压成黑——故 scaleToJPEG
// 先铺一层白底。
const thumbExt = ".jpg"

// SaveThumb 为已落盘的原图生成缩略图，返回缩略图文件名。
//
// 原图比目标宽度还窄时不放大，直接按原尺寸重编码：放大只会变模糊，
// 字节数还可能比原图更大。
//
// 解码失败时返回错误但**不**影响原图：调用方应当记日志并继续，
// 让卡面回退到「有记录但没缩略图」而不是整次上传失败——原图还在，
// 点开弹窗仍然能看。
func (s *Store) SaveThumb(tierID, model string, data []byte) (string, error) {
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("解码截图: %w", err)
	}

	encoded, err := scaleToJPEG(focalCrop(src), ThumbWidth)
	if err != nil {
		return "", err
	}

	name := comboName(tierID, model) + thumbSuffix + thumbExt
	if err := s.writeAtomic(name, encoded); err != nil {
		return "", err
	}
	return name, nil
}

// ThumbName 推导一个组合的缩略图文件名，不碰文件系统。
//
// 读路径要在不开文件的情况下拼出 URL 与判断存在性，而缩略图名
// 完全由组合决定（与原图不同，它的扩展名恒为 .jpg）。
func ThumbName(tierID, model string) string {
	return comboName(tierID, model) + thumbSuffix + thumbExt
}

// focalCrop 从原图里截出放缩略图的那一块，取不到就原样返回。
//
// 返回的是 SubImage——与原图共享底层像素，不复制。调用方紧接着就缩放，
// 不会留着它占内存。
//
// 任何一步算不出合法矩形时都退回整张图：缩略图糊一点仍然可用，
// 裁出一个空矩形会让 jpeg.Encode 报错，整条上传就失败了。
func focalCrop(src image.Image) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < cropMinWidth || h <= 0 {
		return src
	}

	cw := int(float64(w) * cropWidthFrac)
	ch := int(float64(cw) / cropAspect)
	// 裁剪高度超过原图（很宽很矮的截图）时按高度反推宽度，
	// 保住宽高比，宁可裁得窄一点也不要超出边界。
	if ch > h {
		ch = h
		cw = int(float64(ch) * cropAspect)
	}
	if cw <= 0 || ch <= 0 {
		return src
	}

	x := b.Min.X + int(float64(w)*cropLeftFrac)
	y := b.Min.Y + int(float64(h)*cropTopFrac)
	// 夹回边界内：上面的比例是按「报告页」这种版式取的，遇到异常比例的
	// 图（极长截图）算出的起点可能已经越过右/下边界。
	if x+cw > b.Max.X {
		x = b.Max.X - cw
	}
	if y+ch > b.Max.Y {
		y = b.Max.Y - ch
	}
	if x < b.Min.X {
		x = b.Min.X
	}
	if y < b.Min.Y {
		y = b.Min.Y
	}

	rect := image.Rect(x, y, x+cw, y+ch)
	// SubImage 只在 src 实现了该方法时可用。image.Decode 返回的具体类型
	// （YCbCr/RGBA/NRGBA/Paletted）都实现了，但解码器可换，故做类型断言
	// 而不是假定。
	sub, ok := src.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return src
	}
	out := sub.SubImage(rect)
	if out.Bounds().Empty() {
		return src
	}
	return out
}

// scaleToJPEG 把图缩到目标宽度并编码成 JPEG。
//
// 用 draw.CatmullRom 而非 ApproxBiLinear：截图以文字为主，
// 双线性在大比例缩小时会把小字糊成一片灰，而 Catmull-Rom 保边更好。
// 代价是慢几倍，但这是上传时一次性的开销，不在请求读路径上。
func scaleToJPEG(src image.Image, maxWidth int) ([]byte, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("截图尺寸异常: %dx%d", w, h)
	}

	dstW, dstH := w, h
	if w > maxWidth {
		dstW = maxWidth
		// 按比例算高度并至少留 1px：长图的比例极端（如 320:20000），
		// 整数除法会把某些比例算成 0 高，jpeg.Encode 会直接报错。
		dstH = h * maxWidth / w
		if dstH < 1 {
			dstH = 1
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	// 先铺白底：PNG/WebP 的透明区域在 JPEG 里没有对应表示，
	// 不铺底会被编码成黑色，而截图的透明区通常本来是白的。
	xdraw.Draw(dst, dst.Bounds(), image.White, image.Point{}, xdraw.Src)
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Over, nil)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: thumbQuality}); err != nil {
		return nil, fmt.Errorf("编码缩略图: %w", err)
	}
	return buf.Bytes(), nil
}

// writeAtomic 写一个文件，经临时文件 + rename。
//
// 与 Save 里那段同构。抽出来是因为缩略图要走同一套原子性保证：
// 读方（图片端点）可能正在读上一版，看到半张图比看到旧图更糟。
func (s *Store) writeAtomic(name string, data []byte) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("创建截图目录: %w", err)
	}

	tmp, err := os.CreateTemp(s.dir, tempPrefix)
	if err != nil {
		return fmt.Errorf("创建临时缩略图文件: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入临时缩略图文件: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("刷盘临时缩略图文件: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时缩略图文件: %w", err)
	}

	if err := os.Rename(tmpName, filepath.Join(s.dir, name)); err != nil {
		return fmt.Errorf("落盘缩略图: %w", err)
	}
	return nil
}
