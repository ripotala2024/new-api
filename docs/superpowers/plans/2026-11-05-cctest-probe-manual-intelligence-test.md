# cctest-probe 人工智力测试截图 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让管理员按「档位×模型」粒度上传一张人工实测截图（含一行结论与测试日期），卡片上以按钮形式展示、点开弹窗看图，每条带独立对外开关。

**Architecture:** 新增一张 `manual_tests` 表（主键 `(tier_id, model)`，一组合一行）与一个挂卷内的图片目录。图片文件的落盘/读取/删除收进新包 `internal/manualimg`——它对外只暴露四个方法，把文件名哈希、类型嗅探、临时文件原子替换这三件事全部藏在包内，调用方（httpapi）只知道「存一张图」「取一张图」。读路径合并进既有 `/api/overview`，不新开公开列表端点；写路径三个管理员端点。前端在模型卡的分数行加一个按钮，不在卡里常驻缩略图——卡高不变是硬要求。

**Tech Stack:** Go 1.22+（标准库 `net/http` ServeMux、`database/sql` + `glebarez/go-sqlite`、`testify`）、React 19 + antd 5 + Vite（`cctest-probe/web/`）。**不引入任何新依赖**。

**Spec:** `docs/superpowers/specs/2026-11-05-cctest-probe-manual-intelligence-test-design.md`

## Global Constraints

- 本服务是私有 SQLite，**不受**主站三库兼容铁律约束，可用 SQLite 特性；不用 GORM，用 `database/sql`。
- 本服务**不适用**主站的 `common.Marshal` JSON 铁律，直接用 `encoding/json`（既有代码即如此）。
- 环境变量前缀 `CCP_`。本次**不新增**任何环境变量：图片目录从 `CCP_DB_PATH` 推导。
- 不新增任何 Go 依赖。现有直接依赖只有三个（`glebarez/go-sqlite`、`testify`、`yaml.v3`），保持不变。Go 标准库不能解码 webp，故**不得**在服务端生成缩略图。
- 权限只有两档：持有 session 即管理员，否则未登录。无中间态。
- 公开读端点一律挂 `publicGate`；越权一律回 **404**，不回 403。
- 图片上限 **5 MiB**；允许类型仅 `image/png` / `image/jpeg` / `image/webp`；结论上限 **120 rune**。
- 新增/重写的 Go 测试必须用 `testify/require` 做 setup 与致命断言、`testify/assert` 做值检查；表驱动、确定性输入输出。
- 前端用户可见文案走 `testingI18n` 的 `t()`，key 用英文源串。
- 卡片等高约束：未配置人工实测的模型卡必须与改动前**逐像素一致**。

## Review Focus

spec 暗示但没有任务天然覆盖、最可能咬到使用者的五类输入（每条的测试已挂到拥有该代码的任务里）：

1. **模型名含 `/`、档位名含中文** —— `tier`/`model` 走 query 参数，前端漏 `encodeURIComponent` 或后端拿错会直接 404；既有代码里 `Overview.tsx` 的详情链接已经在做 encode，新增三个端点必须同样处理。（测试在 Task 4、Task 6）
2. **非 multipart 的 POST** —— 误用 JSON 提交时 `r.ParseMultipartForm` 会报错，必须回 400 而不是 500 或 panic。（测试在 Task 5）
3. **结论为空串** —— schema 允许（`DEFAULT ''`），spec §9.5 也提到「结论为空时的占位」，所以必须明确允许。后端测试在 Task 5；前端（空结论不渲染成空白行）靠 Task 7 Step 4 的浏览器确认，`web/` 没有测试设施。
4. **图片目录不可写** —— 挂卷只读或权限错时上传必须回 500 并留日志，且库里不留记录。（测试在 Task 2）
5. **`v` 缓存参数缺失或乱值** —— 它只做缓存键，缺了也必须正常出图，否则手敲 URL 排障时会误判成坏了。（测试在 Task 4）

## File Structure

**新建：**

| 文件 | 职责 |
|---|---|
| `internal/manualimg/manualimg.go` | 图片文件存储。藏住文件名哈希、类型嗅探、原子替换、目录创建。 |
| `internal/manualimg/manualimg_test.go` | 上述包的单测。 |
| `internal/store/manual.go` | `manual_tests` 表的读写。 |
| `internal/store/manual_test.go` | 上述的单测。 |
| `internal/httpapi/manual.go` | 四个 handler + `ManualTestView` + 脱敏。 |
| `internal/httpapi/manual_test.go` | 端点测试（权限边界是重点）。 |
| `web/src/components/ManualTestModal.tsx` | 查看弹窗（双角色）。 |
| `web/src/components/ManualTestForm.tsx` | 上传/编辑弹窗（仅管理员）。 |
| `web/src/pages/settings/ManualTestSection.tsx` | Settings 第四个 Tab 的内容。 |

**修改：**

| 文件 | 改什么 |
|---|---|
| `internal/store/migrations.go` | `Migrations()` 追加建表 DDL。 |
| `internal/httpapi/server.go` | `NewServer`/`NewServerWithStatic` 多收 `*manualimg.Store`；注册四条路由。 |
| `internal/httpapi/handlers.go` | `comboModelView` 加字段；`handleOverview` 合并人工实测。 |
| `internal/httpapi/server_test.go` | fixture 构造 `manualimg.Store`。 |
| `cmd/cctest-probe/main.go` | 从 `CCP_DB_PATH` 推导图片目录，构造并传入。 |
| `web/src/lib/types.ts` | `ManualTestView`、`ComboModel.manual_test`、`ManualTestRow`。 |
| `web/src/lib/api.ts` | 三个 API 封装 + 一个绕过 JSON header 的上传通道。 |
| `web/src/pages/Overview.tsx` | `ModelCard` 加查看按钮与上传按钮。 |
| `web/src/pages/Settings.tsx` | 加第四个 Tab。 |
| `web/src/styles/theme.css` | 按钮与 Settings 缩略图样式。 |

### 为什么 `manualimg` 是独立包而不是 httpapi 里的几个函数

跑一遍 deletion test：把它内联回 handler，「哈希文件名 + 嗅探类型 + 写临时文件 + fsync + rename + 删旧文件」这六步会和「解析 multipart + 校验六条 + 写库 + 组装 JSON」混在同一个函数里。那是搬家，不是简化——两组逻辑的失败模式完全不同（前者是文件系统错误，后者是用户输入错误），混在一起时「校验没过要不要清理已落盘的文件」这种问题会反复出现。

收成包之后它是个深模块：对外四个方法，调用方不需要知道文件叫什么、放在哪、怎么保证原子性。**seam 在构造函数**——`manualimg.New(dir)` 让测试可以指向 `t.TempDir()`，而 `NewServer` 收接口值而非路径，意味着将来换成对象存储不必改 handler。

---

## Task 1: `manual_tests` 表与 store 层读写

**Files:**
- Modify: `internal/store/migrations.go`（`Migrations()` 返回值末尾、`schema_meta` 之前）
- Create: `internal/store/manual.go`
- Create: `internal/store/manual_test.go`

**Interfaces:**
- Consumes: 既有 `*store.Store`、`store.Open(dbPath)`。
- Produces:
  ```go
  type ManualTest struct {
      TierID        string
      Model         string
      ImageName     string // 相对图片目录的文件名，不含目录
      ImageType     string // image/png | image/jpeg | image/webp
      ImageSize     int64
      Conclusion    string
      TestedOn      string // YYYY-MM-DD
      PublicVisible bool
      CreatedAt     int64
      UpdatedAt     int64
  }

  // UpsertManualTest 写入或更新一条，返回被替换掉的旧 ImageName（无旧记录时为空串）。
  // 取旧名与写入必须在同一事务内——见 spec §8.3。
  func (s *Store) UpsertManualTest(ctx context.Context, m *ManualTest) (oldImageName string, err error)

  // UpdateManualTestMeta 只改文本字段与开关，不动图片。无记录时返回 sql.ErrNoRows。
  func (s *Store) UpdateManualTestMeta(ctx context.Context, tierID, model, conclusion, testedOn string, publicVisible bool, updatedAt int64) error

  // ManualTestByCombo 无记录返回 (nil, nil)。命名跟既有 RunByID 的惯例，
  // 也避开与 ManualTest 类型同名（虽然 Go 允许，但读起来会打结）。
  func (s *Store) ManualTestByCombo(ctx context.Context, tierID, model string) (*ManualTest, error)
  func (s *Store) AllManualTests(ctx context.Context) ([]ManualTest, error)                  // 按 updated_at DESC
  func (s *Store) DeleteManualTest(ctx context.Context, tierID, model string) (imageName string, err error) // 幂等；无记录返回 ("", nil)
  ```

`ManualTestByCombo` 无记录返回 `(nil, nil)` 而不是 `ErrNoRows`：调用方每一处都要区分「没配过」与「查询出错」，而前者是绝对多数情况，让它走 error 分支会让每个调用点都先 `errors.Is` 一次。

- [ ] **Step 1: 写建表迁移**

在 `Migrations()` 的返回切片里、`schema_meta` 那条**之前**追加（顺序无关紧要，但挨着其他建表语句便于阅读）。DDL 按 spec §7.3 原样，含其中的注释。

- [ ] **Step 2: 写失败的 store 测试**

`internal/store/manual_test.go`。用 `store.Open(filepath.Join(t.TempDir(), "probe.db"))` 建夹具。

```go
func TestUpsertManualTest_ReturnsReplacedImageName(t *testing.T)
// 首次 Upsert → oldImageName 为空串
// 换 ImageName 再 Upsert → oldImageName 是第一次那个名字
// 同名再 Upsert → oldImageName 等于该名字（调用方据此判断不必删）
// 三次之后 AllManualTests 长度仍为 1（主键去重）

func TestUpsertManualTest_PreservesCreatedAt(t *testing.T)
// 第二次 Upsert 传入不同的 CreatedAt，库里 created_at 仍是第一次的值，
// updated_at 变成第二次的值。
// 为什么重要：Settings 表格显示「最后更新」，而 created_at 是「首次配置时间」，
// 覆盖它会让这两列永远相等。

func TestUpdateManualTestMeta_NoRecord(t *testing.T)
// 对没有记录的组合调用 → errors.Is(err, sql.ErrNoRows)

func TestUpdateManualTestMeta_KeepsImageFields(t *testing.T)
// 改完 conclusion/tested_on/public_visible 后，image_name/image_type/image_size 不变

func TestManualTestByCombo_NoRecordReturnsNilNil(t *testing.T)
// got, err := ManualTestByCombo(...); require.NoError; assert.Nil(got)

func TestDeleteManualTest_Idempotent(t *testing.T)
// 删不存在的 → ("", nil)
// 删存在的 → 返回其 imageName，再查 ManualTest 得 nil
// 再删一次 → ("", nil)

func TestAllManualTests_OrderedByUpdatedAtDesc(t *testing.T)
// 插三条不同 updated_at，断言返回顺序
```

- [ ] **Step 3: 跑测试确认失败**

Run: `cd cctest-probe && go test ./internal/store/ -run TestUpsertManualTest -v`
Expected: 编译失败，`undefined: ManualTest`

- [ ] **Step 4: 实现 `internal/store/manual.go`**

`UpsertManualTest` 必须开显式事务：先 `SELECT image_name` 再 `INSERT … ON CONFLICT(tier_id, model) DO UPDATE SET …`，`created_at` 在 UPDATE 分支里不出现（这就是 Step 2 第二个测试要的行为）。布尔列按 `0`/`1` 存取。

- [ ] **Step 5: 跑测试确认通过**

Run: `cd cctest-probe && go test ./internal/store/ -v`
Expected: PASS（含既有测试）

- [ ] **Step 6: 提交**

```bash
git add cctest-probe/internal/store/
git commit -m "feat(cctest-probe): manual_tests 表与 store 层读写"
```

---

## Task 2: `internal/manualimg` 图片文件存储

**Files:**
- Create: `internal/manualimg/manualimg.go`
- Create: `internal/manualimg/manualimg_test.go`

**Interfaces:**
- Consumes: 无（只用标准库）。
- Produces:
  ```go
  // ErrUnsupportedType 表示嗅探出的内容不是允许的三种图片之一。
  var ErrUnsupportedType = errors.New("不支持的图片类型")

  const MaxBytes = 5 << 20 // 5 MiB

  type Store struct { /* dir string */ }

  // New 返回一个以 dir 为根的图片存储。不在此创建目录——首次 Save 时才建，
  // 避免只读挂卷下服务起不来。
  func New(dir string) *Store

  // Save 嗅探类型、落盘、返回文件名与嗅探出的 MIME。
  // 文件名是 sha256(tierID + "\x00" + model)[:16] + 扩展名，故同组合换类型会得到不同文件名。
  // 类型不被允许时返回 ErrUnsupportedType，且不写任何文件。
  func (s *Store) Save(tierID, model string, data []byte) (name string, mime string, err error)

  // Open 打开一张图。文件不存在时返回的 error 满足 errors.Is(err, fs.ErrNotExist)。
  func (s *Store) Open(name string) (*os.File, os.FileInfo, error)

  // Remove 删一张图。文件已不存在视为成功。
  func (s *Store) Remove(name string) error
  ```

`Save` 收 `[]byte` 而不是 `io.Reader`：调用方必须先把请求体读进内存才能嗅探类型并校验大小（上限 5 MiB，内存代价可接受），传 Reader 会让「嗅探消耗了前 512 字节」这件事泄漏到调用方。

- [ ] **Step 1: 写失败的测试**

`internal/manualimg/manualimg_test.go`。构造合法图片字节用标准库 `image/png` 的 `png.Encode` 生成一张 1×1 图（不要塞死十六进制字面量——那读不出意图）；jpeg 同理用 `image/jpeg`。webp 没有标准库编码器，用一段最小合法 WebP 头的字节常量，并注释说明它从哪来。

```go
func TestSave_PNGRoundTrip(t *testing.T)
// Save 后 mime == "image/png"、name 以 ".png" 结尾；
// Open 读回的字节与写入一致

func TestSave_SniffsRealTypeIgnoringNothing(t *testing.T)
// 表驱动：png / jpeg / webp 三种真实字节 → 对应 mime 与扩展名

func TestSave_RejectsNonImage(t *testing.T)
// data 为 []byte("#!/bin/sh\necho hi") →
//   errors.Is(err, ErrUnsupportedType)
//   且 dir 下文件数为 0（含临时文件：用 os.ReadDir 数全部条目）
// 这条是 spec §10 第 5 条契约的下半部分

func TestSave_RejectsGIF(t *testing.T)
// gif 是 DetectContentType 认得但我们不允许的类型，
// 单独一条防止实现写成「只要 image/ 前缀就放行」

func TestSaveNameIsStableAndSeparated(t *testing.T)
// 同 (tier, model) 两次 Save 得到同一个 name
// ("ab","c") 与 ("a","bc") 得到不同 name —— \x00 分隔符的回归

func TestSave_ReplacesInPlaceForSameExt(t *testing.T)
// 同组合用不同内容的 png 存两次：name 相同，Open 读到的是第二次的内容，
// 且 dir 下只有 1 个文件（没留临时文件）

func TestSave_LeavesNoTempFileOnSuccess(t *testing.T)
// Save 成功后 os.ReadDir(dir) 里没有以 ".tmp-" 开头的条目

func TestSave_UnwritableDir(t *testing.T)
// dir 指向一个 0o500 的目录（t.TempDir() 下建子目录再 Chmod）→
// Save 返回非 nil error，且不是 ErrUnsupportedType
// Review Focus 第 4 条。Windows 上 Chmod 语义不同，用 t.Skip 跳过非 unix

func TestOpen_MissingFile(t *testing.T)
// errors.Is(err, fs.ErrNotExist)

func TestRemove_Idempotent(t *testing.T)
// 删不存在的文件 → nil
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd cctest-probe && go test ./internal/manualimg/ -v`
Expected: 编译失败，包不存在

- [ ] **Step 3: 实现 `internal/manualimg/manualimg.go`**

`Save` 的步骤顺序是契约的一部分（spec §8.3）：嗅探并拒绝 → `MkdirAll` → 写 `.tmp-<随机>` → `Sync` → `Close` → `Rename` 到目标名。临时文件在任何中途失败时都要 `os.Remove` 清掉。随机名用 `crypto/rand` 读 8 字节转 hex。

扩展名映射：`image/png`→`.png`、`image/jpeg`→`.jpg`、`image/webp`→`.webp`。

`Open` 要防路径穿越：`name` 必须等于 `filepath.Base(name)`，否则直接返回错误。这是纵深防御——name 来自库而非用户，但库里的值终究是上传时写进去的。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd cctest-probe && go test ./internal/manualimg/ -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add cctest-probe/internal/manualimg/
git commit -m "feat(cctest-probe): 人工实测截图的文件存储层"
```

---

## Task 3: 装配——把图片存储透给 httpapi

这个任务只搬线，不加行为。单独一个 task 是因为它改了 `NewServer` 的签名，牵动既有测试文件；和后面任何功能任务混在一起，review 时就分不清「签名改动」与「新端点」各自的问题。

**Files:**
- Modify: `internal/httpapi/server.go:27-31`（`NewServer` 签名与 `Server` 构造）、`:120-123`（`NewServerWithStatic`）
- Modify: `internal/httpapi/handlers.go:46-54`（`Server` 结构体加字段）
- Modify: `internal/httpapi/server_test.go:63-121`（fixture）
- Modify: `cmd/cctest-probe/main.go:78`（推导目录）、`:129`（传参）

**Interfaces:**
- Consumes: `manualimg.New(dir) *manualimg.Store`（Task 2）。
- Produces:
  ```go
  func NewServer(live *settings.Live, st *store.Store, trigger Trigger,
      availTrigger AvailTrigger, cat Catalog, auth *Auth,
      images *manualimg.Store, logger *slog.Logger) http.Handler

  func NewServerWithStatic(live *settings.Live, st *store.Store, trigger Trigger,
      availTrigger AvailTrigger, cat Catalog, auth *Auth,
      images *manualimg.Store, logger *slog.Logger, static http.Handler) http.Handler
  ```
  `Server` 多一个字段 `images *manualimg.Store`。
  fixture 多一个字段 `images *manualimg.Store`，指向 `t.TempDir()` 下的 `manual-tests`。

`images` 插在 `auth` 之后、`logger` 之前：`logger` 一直是最后一个参数，保持这个惯例比追加省事。

- [ ] **Step 1: 改 `Server` 结构体与两个构造函数**

`handlers.go` 的 `Server` 加字段；`server.go` 两个构造函数加参数并透传。此时还没有路由用到它。

- [ ] **Step 2: 改 fixture**

`server_test.go` 的 `newServerFixture` 里：

```go
images := manualimg.New(filepath.Join(t.TempDir(), "manual-tests"))
h := NewServer(live, st, trigger, availTrigger, cat, auth, images, logger)
```

并把 `images` 存进 `serverFixture`（后续任务的测试要直接往里塞文件）。

- [ ] **Step 3: 改 `main.go`**

图片目录从 `CCP_DB_PATH` 推导（spec §7.2）：

```go
dbPath := envOr("CCP_DB_PATH", defaultDBPath)
st, err := store.Open(dbPath)
// ...
images := manualimg.New(filepath.Join(filepath.Dir(dbPath), "manual-tests"))
```

注意现在 `store.Open(envOr(...))` 是内联写法，要先把路径提成变量。

- [ ] **Step 4: 跑全量测试与构建**

Run: `cd cctest-probe && go build ./... && go test ./...`
Expected: PASS，且 `go vet ./...` 无输出

- [ ] **Step 5: 提交**

```bash
git add cctest-probe/internal/httpapi/ cctest-probe/cmd/
git commit -m "refactor(cctest-probe): 把人工实测图片存储透传给 httpapi"
```

---

## Task 4: 图片端点（两道可见性闸门）

先做读、后做写：权限边界是这个功能最容易出事的地方，而它的测试不需要上传功能存在——直接往 `manualimg.Store` 和库里塞数据即可。

**Files:**
- Create: `internal/httpapi/manual.go`
- Create: `internal/httpapi/manual_test.go`
- Modify: `internal/httpapi/server.go`（注册一条路由）

**Interfaces:**
- Consumes: `store.ManualTestByCombo(ctx, tierID, model)`（Task 1）、`images.Open(name)`（Task 2）、既有 `s.auth.IsAdmin(r)`、`s.isConfigured(tier, model, isAdmin)`。
- Produces: `func (s *Server) handleManualTestImage(w http.ResponseWriter, r *http.Request)`

  测试夹具（同文件内，后续任务复用）：
  ```go
  // seedManualTest 往库与图片目录里塞一条完整记录，返回图片字节。
  func seedManualTest(t *testing.T, f *serverFixture, tier, model string, publicVisible bool) []byte
  // pngBytes 生成一张 1×1 的合法 png。
  func pngBytes(t *testing.T) []byte
  ```

- [ ] **Step 1: 写失败的测试**

```go
func TestManualTestImage_PublicVisibleServedToVisitor(t *testing.T)
// seed(publicVisible=true) → 访客 GET 200，body 等于图片字节，
// Content-Type 是 image/png，
// 响应头含 X-Content-Type-Options: nosniff，
// Cache-Control 含 "private"

func TestManualTestImage_HiddenEntryIs404ForVisitor(t *testing.T)
// seed(publicVisible=false) → 访客 404、管理员 200
// spec §10 第 2 条契约

func TestManualTestImage_GroupHiddenIs404ForVisitor(t *testing.T)
// 用 newServerFixture 的 tweak 把质量 scope 设成分组模式并令目标分组
// PublicHidden=true；seed(publicVisible=true) →
//   访客 404（第二道闸门），管理员 200
// spec §10 第 3 条契约。这是最容易被实现漏掉的一条

func TestManualTestImage_OrphanComboStillServedToAdmin(t *testing.T)
// seed 一个 isConfigured 为假的组合（tier 不在配置里）→
//   管理员 200，访客 404
// 保证第二道闸门没把 §8.2 要求的 orphan 管理能力挡掉

func TestManualTestImage_PublicDisabledIs404ForVisitor(t *testing.T)
// f.disablePublic(t) 后访客 404、管理员 200（publicGate 生效）
// spec §10 第 4 条契约

func TestManualTestImage_MissingFileIs404(t *testing.T)
// seed 后把图片文件删掉 → 管理员与访客都 404
// spec §10 第 12 条契约的一部分

func TestManualTestImage_NoRecordIs404(t *testing.T)
// 没 seed 直接请求 → 404（与「有记录但不可见」同形）

func TestManualTestImage_ServesWithoutVersionParam(t *testing.T)
// 不带 v= 以及带 v=garbage 都返回 200 且内容一致
// Review Focus 第 5 条

func TestManualTestImage_ModelNameWithSlash(t *testing.T)
// tweak 给档位加一个名为 "anthropic/claude-opus-5-5" 的模型，
// 用 url.QueryEscape 构造 target → 200
// Review Focus 第 1 条
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd cctest-probe && go test ./internal/httpapi/ -run TestManualTestImage -v`
Expected: 全部 404（路由未注册），断言 200 的那些失败

- [ ] **Step 3: 实现 handler 与路由**

判定顺序：取 `tier`/`model` → 查库（nil 即 404）→ 若非管理员则两道闸门都要过（`public_visible` 为真 **且** `isConfigured(tier, model, false)` 为真，任一不过 404）→ `images.Open` → 响应头 → `http.ServeContent`。

路由挂在 `server.go` 的公开读端点那一组：
```go
mux.Handle("GET /api/manual-tests/image", s.publicGate(http.HandlerFunc(s.handleManualTestImage)))
```

`ServeContent` 的 `modtime` 用 `FileInfo.ModTime()`，`name` 用库里的 `ImageName`。`Content-Type` 显式设成库里的 `ImageType`（不让 `ServeContent` 按扩展名猜）。

- [ ] **Step 4: 跑测试确认通过**

Run: `cd cctest-probe && go test ./internal/httpapi/ -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add cctest-probe/internal/httpapi/
git commit -m "feat(cctest-probe): 人工实测截图图片端点与双重可见性闸门"
```

---

## Task 5: 写端点（上传 / 改元数据 / 删除）

**Files:**
- Modify: `internal/httpapi/manual.go`
- Modify: `internal/httpapi/manual_test.go`
- Modify: `internal/httpapi/server.go`（注册两条管理员路由）

**Interfaces:**
- Consumes: `store.UpsertManualTest` / `UpdateManualTestMeta` / `DeleteManualTest`（Task 1）、`images.Save` / `Remove` / `manualimg.MaxBytes` / `manualimg.ErrUnsupportedType`（Task 2）。
- Produces:
  ```go
  func (s *Server) handleManualTestSave(w http.ResponseWriter, r *http.Request)
  func (s *Server) handleManualTestDelete(w http.ResponseWriter, r *http.Request)
  ```

  测试夹具：
  ```go
  // postManualTest 构造 multipart 请求。img 为 nil 时不带文件字段。
  func postManualTest(t *testing.T, f *serverFixture, tier, model, conclusion, testedOn string,
      publicVisible bool, img []byte, asAdmin bool) *httptest.ResponseRecorder
  ```

- [ ] **Step 1: 写失败的测试**

```go
func TestManualTestSave_CreatesEntry(t *testing.T)
// 带图上传 → 200；库里有记录，public_visible 为 false（未传该字段时的默认）
// 图片端点随后对管理员 200

func TestManualTestSave_DefaultsToNotPublic(t *testing.T)
// 表单不含 public_visible 字段 → 库里 public_visible 为 0
// spec §8.3「新建时默认不对外」。草稿图直接上公开面是不可逆的

func TestManualTestSave_MetaOnlyUpdate(t *testing.T)
// 先带图建一条，再不带图只传新 conclusion → 200，
// conclusion 变了而 image_name/image_size 不变
// 这是 Settings 拨开关复用 POST 的底层行为（spec §9.3）

func TestManualTestSave_MetaOnlyWithoutExistingRecordIs400(t *testing.T)
// 不带图、库里也没记录 → 400

func TestManualTestSave_RejectsUnconfiguredCombo(t *testing.T)
// tier 不在 QualityCatalogScopes() 里 → 400，且图片目录没新增文件
// spec §10 第 7 条契约

func TestManualTestSave_AllowsSkipReasonCombo(t *testing.T)
// tweak 让某组合的 SkipReason 非空（如含 "image" 的模型名）→ 上传 200
// spec §10 第 8 条契约。这条是「刻意不照搬 handleProbe」的专项回归，
// 没有它后人会顺手统一两处规则

func TestManualTestSave_RejectsNonImage(t *testing.T)
// 文件内容 "#!/bin/sh"、文件名 a.png、part 的 Content-Type 为 image/png
// → 400，图片目录文件数为 0
// spec §10 第 5 条契约

func TestManualTestSave_RejectsOversize(t *testing.T)
// 构造 5 MiB + 1 字节的请求体 → 413，目录无新文件
// spec §10 第 6 条契约

func TestManualTestSave_ConclusionLengthByRune(t *testing.T)
// 表驱动：120 个中文 → 200；121 个中文 → 400
// spec §10 第 9 条契约。按字节算会把中文结论砍到 40 字

func TestManualTestSave_AllowsEmptyConclusion(t *testing.T)
// conclusion 为空串 → 200，库里是空串
// Review Focus 第 3 条

func TestManualTestSave_RejectsFutureDate(t *testing.T)
// tested_on 为明天 → 400；今天 → 200
// spec §10 第 10 条契约

func TestManualTestSave_RejectsMalformedDate(t *testing.T)
// "2026/11/05" 与 "" → 400

func TestManualTestSave_RejectsNonMultipart(t *testing.T)
// 以 application/json 提交 → 400（不是 500，不 panic）
// Review Focus 第 2 条

func TestManualTestSave_ReplaceDeletesOldFile(t *testing.T)
// 先传 png，再传 jpeg（扩展名不同）→
//   旧文件不存在、新文件存在、库里 image_name 指向新文件、updated_at 变大
// spec §10 第 11 条契约

func TestManualTestSave_RequiresAdmin(t *testing.T)
// 未登录 → 401

func TestManualTestDelete_RemovesRowAndFile(t *testing.T)
// seed 后 DELETE → 200；库里无记录、文件不存在、图片端点 404

func TestManualTestDelete_Idempotent(t *testing.T)
// 对不存在的组合 DELETE → 200
// spec §10 第 13 条契约

func TestManualTestDelete_RequiresAdmin(t *testing.T)
// 未登录 → 401
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd cctest-probe && go test ./internal/httpapi/ -run TestManualTestSave -v`
Expected: FAIL（路由未注册，全部 404）

- [ ] **Step 3: 实现两个 handler**

`handleManualTestSave` 的校验顺序按 spec §8.3 的六条，顺序不能换——`isConfigured` 必须在读请求体之前，否则一个未配置组合的 5 MiB 上传会被完整读进内存才拒掉。

请求体读取：`r.Body = http.MaxBytesReader(w, r.Body, manualimg.MaxBytes + multipartSlack)`，其中 `multipartSlack` 是给 multipart 头部留的余量（取 1 MiB，定义成包级常量并注明理由：表单边界、文件名、其余文本字段都算在请求体里，掐死在 5 MiB 会让一张 4.9 MiB 的图因为表单开销被误拒）。超限时 `ParseMultipartForm` 返回的错误要映射成 **413** 而不是 400。

落盘与写库的顺序（spec §8.3）：`images.Save` → `store.UpsertManualTest`（拿回 oldImageName）→ 若 `oldImageName != ""` 且不等于新名则 `images.Remove(oldImageName)`。写库失败时要 `images.Remove` 刚落的新文件。

`handleManualTestDelete`：先 `store.DeleteManualTest` 拿回 imageName，再 `images.Remove`。顺序与上传相反，理由是「不能留下指向不存在文件的记录」。

路由：
```go
mux.Handle("POST /api/manual-tests", auth.RequireAdmin(http.HandlerFunc(s.handleManualTestSave)))
mux.Handle("DELETE /api/manual-tests", auth.RequireAdmin(http.HandlerFunc(s.handleManualTestDelete)))
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd cctest-probe && go test ./internal/httpapi/ -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add cctest-probe/internal/httpapi/
git commit -m "feat(cctest-probe): 人工实测截图上传与删除端点"
```

---

## Task 6: 读路径——合并进 overview，加管理员总览

**Files:**
- Modify: `internal/httpapi/handlers.go:72-76`（`comboModelView`）、`:130-156`（`handleOverview`）
- Modify: `internal/httpapi/manual.go`（`ManualTestView`、脱敏、`handleManualTests`）
- Modify: `internal/httpapi/manual_test.go`
- Modify: `internal/httpapi/server.go`（注册一条路由）

**Interfaces:**
- Consumes: `store.AllManualTests(ctx)`（Task 1）、`images.Open`（Task 2）、既有 `s.tierSkeleton(isAdmin)`、`cfg.QualityCatalogScopes()`。
- Produces:
  ```go
  type ManualTestView struct {
      ImageURL      string `json:"image_url"`
      Conclusion    string `json:"conclusion"`
      TestedOn      string `json:"tested_on"`
      PublicVisible *bool  `json:"public_visible,omitempty"` // 仅管理员
  }

  // SanitizeManualTest 是唯一允许产出对外人工实测视图的函数。
  // 不可见或文件缺失时返回 nil——调用方据此决定不下发该字段。
  func (s *Server) SanitizeManualTest(m store.ManualTest, isAdmin bool) *ManualTestView

  func (s *Server) handleManualTests(w http.ResponseWriter, r *http.Request)
  ```

  `/api/manual-tests` 的每行（仅管理员，故不需要指针脱敏）：
  ```go
  type manualTestRow struct {
      TierID         string `json:"tier_id"`
      TierName       string `json:"tier_name"`
      ParentTierName string `json:"parent_tier_name,omitempty"`
      Model          string `json:"model"`
      ImageURL       string `json:"image_url"`
      Conclusion     string `json:"conclusion"`
      TestedOn       string `json:"tested_on"`
      PublicVisible  bool   `json:"public_visible"`
      ImageMissing   bool   `json:"image_missing"`
      Orphan         bool   `json:"orphan"`
      UpdatedAt      int64  `json:"updated_at"`
  }
  ```

`SanitizeManualTest` 是 `Server` 的方法而非包级函数（与 `SanitizeRun` 不同）：它要查文件是否存在和 `isConfigured`，两者都需要 `Server` 的依赖。沿用 `sanitize.go` 的「唯一出口」纪律——注释里要写明这一点，否则后人会在新 handler 里各写一遍筛选。

- [ ] **Step 1: 写失败的测试**

```go
func TestOverview_VisibleManualTestForVisitor(t *testing.T)
// seed(publicVisible=true) → 访客拿到 manual_test，
// 含 image_url / conclusion / tested_on，
// 且 **不含** public_visible 键（用 map[string]any 断言键不存在）

func TestOverview_HiddenManualTestOmittedForVisitor(t *testing.T)
// seed(publicVisible=false) → 访客的该模型对象里没有 manual_test 键；
// 管理员拿到且 public_visible 为 false
// spec §10 第 1 条契约

func TestOverview_MissingImageFileOmitted(t *testing.T)
// seed 后删文件 → 管理员与访客的 overview 都不含 manual_test
// spec §10 第 12 条契约

func TestOverview_ManualTestDoesNotAffectScore(t *testing.T)
// 同一组合先 seedCompletedRun，分别在有/无 manual_test 两种情况下取 overview，
// 断言 latest.total_score 与 latest.verdict_key 完全一致
// spec §10 第 14 条契约

func TestOverview_ManualTestIgnoresRetentionWindow(t *testing.T)
// tested_on 设成一年前、Public.RetentionDays=90 → 访客仍拿到 manual_test
// spec §10 第 15 条契约（§9.6 的决定）

func TestManualTests_ListsConfiguredEntries(t *testing.T)
// 管理员 GET /api/manual-tests → 含 tier_name（不是裸 id）、
// image_missing 为 false、orphan 为 false

func TestManualTests_FlagsMissingImage(t *testing.T)
// 删文件后 → 该行 image_missing 为 true，conclusion 与 tested_on 照常下发
// （它们是人写的，有价值）

func TestManualTests_FlagsOrphan(t *testing.T)
// seed 一个不在配置里的 tier → orphan 为 true，
// tier_name 回落为原始 id，且接口整体仍是 200（不能因为孤儿数据报错）

func TestManualTests_RequiresAdmin(t *testing.T)
// 未登录 → 401

func TestManualTests_ImageURLEncodesModelName(t *testing.T)
// 模型名含 "/" 时，image_url 里的 model 参数是 encode 过的，
// 直接拿它请求能 200
// Review Focus 第 1 条
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd cctest-probe && go test ./internal/httpapi/ -run 'TestOverview_Manual|TestManualTests' -v`
Expected: FAIL

- [ ] **Step 3: 实现**

`comboModelView` 加 `ManualTest *ManualTestView \`json:"manual_test,omitempty"\``。

`handleOverview` 里在现有 `byCombo` 那段之后，用 `AllManualTests` 建第二个 map（key 同样是 `tier+"|"+model`），与骨架对齐时调 `SanitizeManualTest` 填入（返回 nil 就不填）。**不调 `retentionFloor`**（§9.6）。

`ImageURL` 用 `url.Values` 构造 query，带 `v=<updated_at>`，不要手拼字符串。

`handleManualTests` 的 `tier_name` 从 `cfg.QualityCatalogScopes()` 建一次 `id → scope` 的 map 后查；查不到即 `orphan = true` 且 `TierName = TierID`。

路由挂在管理员组：
```go
mux.Handle("GET /api/manual-tests", auth.RequireAdmin(http.HandlerFunc(s.handleManualTests)))
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd cctest-probe && go test ./internal/... -v`
Expected: PASS

- [ ] **Step 5: 提交**

```bash
git add cctest-probe/internal/httpapi/
git commit -m "feat(cctest-probe): overview 合并人工实测与管理员总览端点"
```

---

## Task 7: 前端类型、API 封装与查看弹窗

后端到此完整可用。前端三个任务按「看 → 写 → 管理」推进，每个都能单独在浏览器里验。

**Files:**
- Modify: `web/src/lib/types.ts`
- Modify: `web/src/lib/api.ts`
- Create: `web/src/components/ManualTestModal.tsx`
- Modify: `web/src/pages/Overview.tsx`（`ModelCard` 的 `mcard-score-wrap`）
- Modify: `web/src/styles/theme.css`

**Interfaces:**
- Consumes: Task 6 的 `/api/overview` 响应形状。
- Produces:
  ```ts
  // types.ts
  export interface ManualTestView {
    image_url: string;
    conclusion: string;
    tested_on: string;
    public_visible?: boolean;
  }
  // ComboModel 加 manual_test?: ManualTestView

  export interface ManualTestRow {
    tier_id: string; tier_name: string; parent_tier_name?: string;
    model: string; image_url: string; conclusion: string; tested_on: string;
    public_visible: boolean; image_missing: boolean; orphan: boolean;
    updated_at: number;
  }

  // api.ts
  export const fetchManualTests: () => Promise<{ items: ManualTestRow[] }>;
  export const saveManualTest: (form: FormData) => Promise<void>;
  export const deleteManualTest: (tier: string, model: string) => Promise<void>;
  ```

  ```tsx
  // ManualTestModal.tsx — 查看弹窗，双角色
  export default function ManualTestModal(props: {
    model: string;
    view: ManualTestView;
    open: boolean;
    onClose: () => void;
    /** 管理员才传。点了就关掉本弹窗并打开编辑表单。 */
    onEdit?: () => void;
  }): JSX.Element
  ```

`saveManualTest` 不能走现有的 `request()` helper——那个无条件设 `Content-Type: application/json`，会把 multipart 的 boundary 冲掉。要么在 `request` 里加一个「body 是 FormData 就不设该头」的分支，要么单写一个 `requestForm`。选前者并在那行加注释说明原因。

- [ ] **Step 1: 加类型与 API 封装**

`types.ts` 与 `api.ts` 按上面的 Interfaces 写。`deleteManualTest` 用 `URLSearchParams` 拼 query，不手拼（模型名含 `/`，Review Focus 第 1 条）。

- [ ] **Step 2: 写查看弹窗**

`ManualTestModal.tsx` 按 spec §9.1「Modal 内容」：标题是 `` `${model} · 人工实测` ``，然后结论（完整显示，不省略）、日期（`muted`）、截图。

截图用 antd `<Image>`：`width="100%"`、容器 `max-height: 70vh` 且纵向滚动（长图是主力用例，按比例缩会看不清）。`alt` 写 `` `${model} 人工实测结果截图` ``。

Modal 设 `destroyOnClose`，否则关掉后 `<img>` 仍挂着，下次打开不会重新请求——更要紧的是不设它等于页面加载时就预拉所有原图，spec §9.1 避开的正是这个。

`onEdit` 存在时底部多一个「编辑」按钮。

- [ ] **Step 3: 卡片上加查看按钮**

`Overview.tsx` 的 `ModelCard`：`mcard-score-wrap` 里、`VerdictTag` 之后，`view.manual_test` 存在时渲染一个按钮，文字 `t('Manual test')`。点击打开 `ManualTestModal`。

管理员且 `manual_test.public_visible === false` 时，按钮要带出「未对外」提示（文字后缀或小圆点 + `title`）。

样式约束（spec §9.1）：**不得**复用 `score-*` / `st-*` 那套随分数变色的类名——它紧邻判定标签，套上同样的绿/黄/红会被读成评级的一部分。用中性色，新增 `.mcard-manual-btn` 类。

- [ ] **Step 4: 验证卡高不变**

Run: `cd cctest-probe/web && bun run build`
Expected: 构建通过，无类型错误

然后 `./ccp-dev.sh up`（或该脚本的等价命令）起本地环境，在浏览器里确认：
- 没有 `manual_test` 的卡与改动前高度一致；
- 给一个组合塞上数据后（可直接写库 + 放文件，此时上传 UI 还没做），**同行其他三张卡的高度不变**。

这一条是 spec §4 反目标第 3 条，必须肉眼确认，不能只靠构建通过。

- [ ] **Step 5: 提交**

```bash
git add cctest-probe/web/src/lib/ cctest-probe/web/src/components/ManualTestModal.tsx \
        cctest-probe/web/src/pages/Overview.tsx cctest-probe/web/src/styles/theme.css
git commit -m "feat(cctest-probe): 看板卡片人工实测查看入口"
```

---

## Task 8: 上传/编辑表单

**Files:**
- Create: `web/src/components/ManualTestForm.tsx`
- Modify: `web/src/pages/Overview.tsx`（`mcard-top` 加上传按钮、接上 `onEdit`）

**Interfaces:**
- Consumes: `saveManualTest` / `deleteManualTest`（Task 7）。
- Produces:
  ```tsx
  export default function ManualTestForm(props: {
    tierID: string;
    model: string;
    /** 已有记录时传入，用于预填与显示当前图。 */
    current?: ManualTestView;
    open: boolean;
    onClose: () => void;
    /** 保存或删除成功后调用，调用方据此刷新数据。 */
    onSaved: () => void;
  }): JSX.Element
  ```

- [ ] **Step 1: 写表单组件**

四个字段（spec §9.2）：
- 图片：antd `Upload`，`beforeUpload` 返回 `false` 自己管文件（不走 antd 的自动上传）。`accept=".png,.jpg,.jpeg,.webp"`。已有图时显示当前图并提示「重新选择将替换当前截图」。
- 结论：`Input`，`maxLength={120}`、`showCount`。允许为空。
- 测试日期：`DatePicker`，默认今天，`disabledDate` 禁掉未来。提交时格式化成 `YYYY-MM-DD`。
- 对外展示：`Switch`，新建时默认关。

提交走 `FormData`，字段名与 spec §8.3 一致：`tier` / `model` / `conclusion` / `tested_on` / `public_visible` / `image`。没选新图时**不要**附 `image` 字段（后端据此走「只改元数据」分支）。

已有记录时底部多一个「删除」按钮，走 `Popconfirm` 二次确认（不可逆操作，与 `group-purge` 在前端的处理方式一致）。

错误处理：后端的 400/413 都带 `{"error": "..."}`，`ApiError.message` 直接 `message.error` 出来即可——后端的文案已经是中文且可读。

- [ ] **Step 2: 卡片上加上传按钮**

`mcard-top` 里、现有「立即深测」雷电按钮旁，管理员可见。图标 `PictureOutlined`。恒在（与查看按钮不同，后者只在已配置时出现）。

同时把 Task 7 的 `ManualTestModal` 的 `onEdit` 接到这个表单上。

- [ ] **Step 3: 保存后刷新**

`onSaved` 里调 `load()`（Overview 已有的那个），**不要**只改本地 state：`image_url` 的 `v` 参数由服务端按新 `updated_at` 生成，本地拼不出来，拼错就会继续显示旧图的缓存。

- [ ] **Step 4: 验证**

Run: `cd cctest-probe/web && bun run build`
Expected: 构建通过

浏览器里走四条路径：上传新图 → 只改结论 → 只拨开关 → 删除。其中拨开关要在**未登录窗口**确认访客侧的出现与消失。

- [ ] **Step 5: 提交**

```bash
git add cctest-probe/web/src/components/ManualTestForm.tsx cctest-probe/web/src/pages/Overview.tsx
git commit -m "feat(cctest-probe): 人工实测截图上传与编辑表单"
```

---

## Task 9: Settings 总览区块

**Files:**
- Create: `web/src/pages/settings/ManualTestSection.tsx`
- Modify: `web/src/pages/Settings.tsx:372-420`（`items` 数组加第四项）
- Modify: `web/src/styles/theme.css`（表格缩略图）

**Interfaces:**
- Consumes: `fetchManualTests` / `saveManualTest` / `deleteManualTest`（Task 7）、`ManualTestForm`（Task 8）、`fetchConfig`（既有，用于组合选择器）。
- Produces: `export default function ManualTestSection(): JSX.Element`

- [ ] **Step 1: 写区块组件**

一张 antd `Table`，**只列已配置的条目**（spec §9.3：组合数几百个，全列会把真正配过的几条淹掉）。

列：档位（分组模式下显示 `父档位 / 分组`）、模型、缩略图、结论、测试日期、对外开关、最后更新、操作。

- 缩略图直接用 `image_url` 原图 + CSS 限高。这里是唯一出现缩略图的地方，且仅管理员可见、条目数个位数到几十，不需要服务端派生。
- 对外开关在表里直接拨，走 `saveManualTest`（不带 `image` 字段）。**表头要注明「此页改动立即生效，不需要保存」**——这个 Tab 的其他区块都是「改完统一保存」，不说明会让人以为拨了还没提交。
- `image_missing` 为真的行整行标警示色，缩略图位置显示「图片文件缺失」，结论与日期照常显示，只给删除入口。
- `orphan` 为真的行标出「该组合已不在配置中」，只给删除入口。
- 操作列：编辑（开 `ManualTestForm`）、删除（`Popconfirm`）。

「添加」按钮 → 档位 `Select` + 模型 `Select`（数据取 `fetchConfig()` 的骨架，`showSearch`），选完开 `ManualTestForm`。

空状态文案：`t('No manual test results configured yet')`，渲染成一句说明这是正常的话，不要用 antd 默认的「暂无数据」。

- [ ] **Step 2: 挂到 Settings 的 Tab 上**

`Settings.tsx` 的 `items` 数组加第四项，`key: 'manual'`，label 用纯文本「人工实测」（不走 `TabLabel` 的 dirty 标记——这个区块立即生效，没有未保存状态）。

- [ ] **Step 3: 验证**

Run: `cd cctest-probe/web && bun run build`
Expected: 构建通过

浏览器里确认：空状态文案、添加流程、拨开关立即生效、删除后行消失。手工删掉一个图片文件后刷新，确认该行标出「图片文件缺失」且还能删。

- [ ] **Step 4: 提交**

```bash
git add cctest-probe/web/src/pages/settings/ManualTestSection.tsx \
        cctest-probe/web/src/pages/Settings.tsx cctest-probe/web/src/styles/theme.css
git commit -m "feat(cctest-probe): Settings 人工实测总览区块"
```

---

## Task 10: 全量验证与文档

**Files:**
- Modify: `cctest-probe/README.md`
- Modify: `cctest-probe/docs/probe-contract.md`（若其中列了端点清单）

- [ ] **Step 1: 后端全量测试与 vet**

Run: `cd cctest-probe && go vet ./... && go test ./...`
Expected: PASS，vet 无输出

- [ ] **Step 2: 前端构建**

Run: `cd cctest-probe/web && bun run build`
Expected: 成功，无类型错误

- [ ] **Step 3: 容器构建阶段的测试**

Run: `cd cctest-probe && docker build --target test .`
Expected: 成功（Dockerfile 已有 `test` 阶段跑 `go test ./...`）

若本机 Docker 不可用，明确声明该步跳过，不要当作通过。

- [ ] **Step 4: 更新 README**

在端点清单与目录结构处补上：新增的三个端点、`manual_tests` 表、`data/manual-tests/` 目录。

**同时写明备份注意事项**（spec §13）：挂卷里现在除了 `probe.db` 还有 `manual-tests/` 目录，两者必须一起备份——只恢复库会让所有截图变成「图片文件缺失」。这是本功能第一次让挂卷里出现第二类需要备份的东西。

- [ ] **Step 5: 提交**

```bash
git add cctest-probe/README.md cctest-probe/docs/
git commit -m "docs(cctest-probe): 人工实测截图功能与备份注意事项"
```
