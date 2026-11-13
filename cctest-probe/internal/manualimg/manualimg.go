// Package manualimg 存取人工智力测试截图的图片文件。
//
// # 为什么图存文件而不是入库
//
// 图片走 http.ServeContent 能让浏览器正常缓存（ETag / Last-Modified 由标准库
// 给），而 BLOB 要么每次从库里读出来重新吐、要么自己造缓存头。单张几百 KB 的
// 截图进库也会让 probe.db 的备份体积与 WAL 增长失去可预测性。
//
// 代价是「库里有记录、文件没了」这一不一致态成为可能。调用方必须据
// Open 返回的 fs.ErrNotExist 做降级，而不是当成服务故障。
//
// # 为什么这是一个独立的包
//
// 「哈希文件名 + 嗅探类型 + 原子替换」与「解析表单 + 校验输入 + 写库」的失败
// 模式完全不同：前者是文件系统错误，后者是用户输入错误。混在一个 handler 里
// 会让「校验没过要不要清理已落盘的文件」这类问题反复出现。
//
// 对外只有四个符号加两个常量，调用方不需要知道文件叫什么、放在哪、
// 怎么保证原子性。seam 在 New——测试指向 t.TempDir()，将来换对象存储
// 也不必改 handler。
package manualimg

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
)

// ErrUnsupportedType 表示嗅探出的内容不是允许的三种图片之一。
//
// 调用方要把它映射成 400 而非 500：这是用户送错了东西，不是我们坏了。
var ErrUnsupportedType = errors.New("不支持的图片类型")

// MaxBytes 是单张截图的上限。
//
// 调用方负责在读请求体时就掐住（http.MaxBytesReader），不要指望 Save
// 来拦——那时字节已经全进内存了。
const MaxBytes = 5 << 20 // 5 MiB

// nameHexLen 是文件名取的 hex 字符数。
//
// 64 位对几百个组合足够，而短名便于排障时肉眼对照库里的 image_name。
const nameHexLen = 16

// tempPrefix 开头的条目永远不是有效图片。
//
// Open 按名字精确查找，不会命中它们；留这个前缀是为了让残留的中间态
// 在 ls 里一眼可辨。
const tempPrefix = ".tmp-"

// allowedTypes 是嗅探结果到扩展名的映射。
//
// 用白名单而非「image/ 前缀」：DetectContentType 认得 gif、bmp、ico 等，
// 而我们只想接这三种。前缀判断会让 gif 悄悄通过。
var allowedTypes = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/webp": ".webp",
}

// Store 是以某个目录为根的图片存储。
type Store struct {
	dir string
}

// New 返回一个以 dir 为根的图片存储。
//
// 刻意不在此创建目录：只读挂卷下 MkdirAll 会失败，而那时服务应该照常起来
// （看板与可用性检测都不依赖这个目录），只是上传会报错。
func New(dir string) *Store { return &Store{dir: dir} }

// Dir 返回图片目录，供日志与排障使用。
func (s *Store) Dir() string { return s.dir }

// Save 嗅探类型、落盘，返回文件名与嗅探出的 MIME。
//
// 文件名是 sha256(tierID + "\x00" + model) 的前 16 个 hex 字符加扩展名。
// 同组合换图片类型会得到不同文件名，故调用方必须用返回的新名与库里的旧名
// 比较，不同则删旧文件。
//
// 类型不被允许时返回 ErrUnsupportedType 且不写任何文件。
func (s *Store) Save(tierID, model string, data []byte) (string, string, error) {
	mime := http.DetectContentType(data)
	ext, ok := allowedTypes[mime]
	if !ok {
		return "", "", fmt.Errorf("%w: %s", ErrUnsupportedType, mime)
	}
	name := comboName(tierID, model) + ext

	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return "", "", fmt.Errorf("创建截图目录: %w", err)
	}

	// 先写临时文件再 rename：同名覆盖在同一文件系统内是原子的，
	// 读方不会看到半张图。
	tmp, err := os.CreateTemp(s.dir, tempPrefix)
	if err != nil {
		return "", "", fmt.Errorf("创建临时截图文件: %w", err)
	}
	tmpName := tmp.Name()
	// 任何中途失败都要清掉临时文件；成功路径上 rename 之后这次 Remove
	// 是无操作（文件已不在原名下）。
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", "", fmt.Errorf("写入临时截图文件: %w", err)
	}
	// Sync 后再 Close：断电时 rename 过的文件必须有完整内容，
	// 否则库里有记录而文件是截断的。
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", "", fmt.Errorf("刷盘临时截图文件: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", fmt.Errorf("关闭临时截图文件: %w", err)
	}

	if err := os.Rename(tmpName, filepath.Join(s.dir, name)); err != nil {
		return "", "", fmt.Errorf("落盘截图: %w", err)
	}
	return name, mime, nil
}

// Open 打开一张图，同时返回它的 FileInfo（ServeContent 要 ModTime 与 Size）。
//
// 文件不存在时返回的 error 满足 errors.Is(err, fs.ErrNotExist)，
// 调用方据此回 404。
func (s *Store) Open(name string) (*os.File, os.FileInfo, error) {
	if err := validName(name); err != nil {
		return nil, nil, err
	}
	f, err := os.Open(filepath.Join(s.dir, name))
	if err != nil {
		// 不包装：调用方要用 errors.Is(err, fs.ErrNotExist) 判定，
		// 而 %w 包装后仍可 Is，但这里直接回更省一层。
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("读取截图信息: %w", err)
	}
	return f, info, nil
}

// readImage 把一整张图读进内存，供缩略图补生成用。
//
// 文件最大 MaxBytes（5 MiB），一次读完比流式解码简单，且补生成是
// 启动期的串行操作，不会同时持有多张。
func (s *Store) readImage(name string) ([]byte, error) {
	if err := validName(name); err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(s.dir, name))
}

// ThumbVersion 返回缩略图的缓存键：它自己的 mtime 与字节数。
//
// 不复用原图的 updated_at：裁剪规则改动后重新生成缩略图时，原图与库里的
// 时间戳都没变，共用原图的键会让 URL 不变，而缩略图响应带 immutable，
// 浏览器永远不回源（见 httpapi.manualThumbPath 的注释）。
//
// 文件不存在时返回 "0"：调用方只在 Exists 为真时才拼 URL，走到这里就是
// 竞态（刚被删），给个确定值比返回错误让调用方多一条分支简单。
func (s *Store) ThumbVersion(tierID, model string) string {
	name := ThumbName(tierID, model)
	if err := validName(name); err != nil {
		return "0"
	}
	info, err := os.Stat(filepath.Join(s.dir, name))
	if err != nil {
		return "0"
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 10) +
		"-" + strconv.FormatInt(info.Size(), 10)
}

// Exists 报告一张图是否还在。
//
// 给读路径用：overview 要对「库里有行、文件没了」降级成「没配过」，
// 而为此开一次文件句柄再关掉是浪费。
func (s *Store) Exists(name string) bool {
	if err := validName(name); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(s.dir, name))
	return err == nil
}

// Remove 删一张图。文件已不存在视为成功。
func (s *Store) Remove(name string) error {
	if err := validName(name); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.dir, name)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("删除截图: %w", err)
	}
	return nil
}

// RemoveThumb 删一个组合的缩略图。文件已不存在视为成功。
//
// 独立于 Remove 而非在其中顺手删：Remove 的入参是**原图文件名**，
// 而缩略图名由组合推导（扩展名恒为 .jpg，与原图不一定相同）。
// 换图类型时 Remove(旧原图名) 删不到缩略图，它会被同名覆盖；
// 而删整条记录时必须显式删掉它，否则挂卷里留一个没人引用的孤儿。
func (s *Store) RemoveThumb(tierID, model string) error {
	return s.Remove(ThumbName(tierID, model))
}

// comboName 把一个组合映射成稳定的文件名主干。
//
// \x00 分隔是必须的：直接拼接会让 ("ab","c") 与 ("a","bc") 撞到同一个文件。
// 模型名含 /、点号、冒号，档位名含中文，都不能直接进文件名。
func comboName(tierID, model string) string {
	sum := sha256.Sum256([]byte(tierID + "\x00" + model))
	return hex.EncodeToString(sum[:])[:nameHexLen]
}

// validName 拒绝任何带路径成分的名字。
//
// 纵深防御：name 来自库而非请求，但库里的值终究是上传时写进去的，
// 而「文件名」这个概念在这个包里是单层的。
func validName(name string) error {
	if name == "" || name != filepath.Base(name) || name == "." || name == ".." {
		return fmt.Errorf("非法截图文件名 %q", name)
	}
	return nil
}
