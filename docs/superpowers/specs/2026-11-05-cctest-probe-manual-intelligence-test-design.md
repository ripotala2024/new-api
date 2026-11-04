# cctest-probe 人工智力测试截图 — 设计文档

- 日期：2026-11-05
- 服务：`cctest-probe/`
- 相关设计：`2026-10-19-cctest-probe-portal-design.md`（主设计）、`2026-10-20-cctest-probe-availability-design.md`
- 状态：待实施

## 1. 意图

cctest-probe 现在只有一种证据来源：付费调 cctest.ai 做的机器检测，产出 11 维评分、总分与
判定（official / reversed / …）。这套证据回答的是「这个模型是不是被换掉了」，不回答
「这个模型到底聪不聪明」。

有些模型的掺假不表现为指纹异常，而表现为答题质量下滑；也有些时候客户不信机器分数，要看
具体题目的实际作答。这两种情况都要人去打开对话框实测，然后把结果截图。

本功能就是把那张截图放到看板上，让它和机器分数并列展示。

### 为什么不做成自动化

人工智力测试的价值恰恰在于「人看过」。判题标准会变，题目会随模型能力演进，结论是带主观
判断的一句话。把它自动化就退化成了又一套机器评分，而我们已经有一套。

### 为什么要能按模型单独开

绝大多数模型不会做人工实测——那是要人花时间的。全局开关会让没做过实测的模型卡上出现空位
或「暂无」占位，而几百个组合里只有几条配过，页面会被占位淹掉。所以开关必须下到
「档位 × 模型」这一粒度，且**默认不配置即不存在**。

## 2. 目标

1. 管理员能为任一「档位 × 模型」组合上传一张人工实测截图，附一行结论和一个人工测试日期。
2. 每个组合独立的对外开关，控制访客侧是否展示。开关关闭时管理员仍能看到已上传的内容。
3. 看板模型卡上展示：缩略图 + 一行结论 + 日期，点缩略图看大图。
4. 两个管理入口：看板卡片上就地上传（快速），Settings 页一个区块做总览与批量管理。

## 3. 非目标

- **不做历史版本**。一个组合只保留最新一张截图，重新上传即替换。要对比历史自己存图。
- **不做图组**。一个组合一张图。要展示多道题自己拼成长图再上传。
- **不参与评分**。人工结论不进总分、不进趋势折线、不改判定标签、不影响
  `runTone` / `VerdictTag` 的任何取值。它是并列的第二个证据来源，不是机器分数的修正项。
- **不做审核流**。管理员上传即生效（受对外开关约束），没有二次审批。
- **不绑定 cctest 检测记录**。截图挂在组合上，不挂在 `probe_runs` 某一行上。

## 4. 反目标（做成这样就算失败）

- 开关关掉之后，访客仍能通过猜 URL 拿到图片。
- 库里有记录但图片文件已不在，页面上显示成破图而不是「无」。
- 没配过人工实测的模型卡，布局与现在产生可见差异（多出空白、占位、或高度跳动）。
- 上传一张 20MB 的 PNG 把挂卷撑满，或上传一个改名成 `.png` 的可执行文件被原样回吐。
- 人工结论被误解成机器评分的一部分（比如显示在总分旁边、用同一套配色）。

## 5. 一处笔误判定

需求原话是「每天记录增加一个开关」。已与需求方确认按**笔误**处理：开关是按
「档位 × 模型」配的一个布尔项，不是按日期逐条配的。`probe_runs` 的每行记录不新增任何开关。

## 6. 现有骨架（实施者需要知道的上下文）

- 质量检测的单位是 **quality scope × model**。`QualityByGroup` 开启时 scope 即分组，
  `scope.ID` 是分组 id；关闭时 scope 即档位。库里 `probe_runs.tier_id` 存的就是 scope id
  （见 `store.Run.TierID` 注释）。本功能沿用同一口径与同一列名 `tier_id`。
- 看板 `web/src/pages/Overview.tsx` 的 `ModelCard` 一张卡对应一个组合，自上而下：
  模型名 → 大号总分 + 判定标签 → 上次检测时间 → 七次趋势折线（`QualityTrendLine`）。
- 权限只有两档（`internal/httpapi/server.go` 包注释）：持有 session 即管理员，否则未登录。
  所有公开读端点挂 `publicGate`，`public.enabled` 为 false 时对非管理员回 404。
- 配置分两层：`probe.yaml` + env 是唯一真相（结构与密钥），`settings_revisions` 存管理员
  在页面上做的覆盖（`config.Override`）。
- 组合合法性统一走 `Server.isConfigured(tierID, model, isAdmin)`。

## 7. 数据存储

### 7.1 为什么图存文件、库里只记路径

需求方已拍板：图落文件系统，SQLite 只存元数据。

理由：图片走 `http.ServeFile` 能让浏览器正常缓存（`ETag` / `Last-Modified` 由标准库给），
而 BLOB 要么每次从库里读出来重新吐、要么自己造缓存头。单张几百 KB 的截图进库也会让
`probe.db` 的备份体积与 WAL 增长失去可预测性——那个库现在是 3.6MB，图进去之后一年就不是
一个量级了。

代价是「库里有记录、文件没了」这一不一致态成为可能。第 7.4 节给出处理方式。

### 7.2 目录与文件名

图片目录与 SQLite 同在挂卷下：`$(dirname CCP_DB_PATH)/manual-tests/`。

不新增环境变量：图与库必须在同一个卷里，否则「备份了库没备份图」会直接造成第 7.4 节
那种不一致，而两个独立路径配置几乎一定会被配到两个卷上。容器里 `CCP_DB_PATH` 默认
`/app/data/probe.db`，故图片落 `/app/data/manual-tests/`，已在 `VOLUME` 内。

文件名**不得**由 tier id 与模型名直接拼成：模型名含 `/`（如 `anthropic/claude-*`）、
点号与冒号，tier 名含中文。方案：

```
<sha256(tierID + "\x00" + model)[:16]>.<ext>
```

- `\x00` 分隔是必须的：直接拼接会让 `("ab","c")` 与 `("a","bc")` 撞到同一个文件。
- 取 16 个 hex 字符（64 位）足够：组合数是几百，碰撞概率可忽略，而短名便于排障时肉眼对照。
- `ext` 由服务端按**嗅探出的真实类型**决定（第 8.3 节），不取客户端文件名后缀。

同一组合重新上传时，若新旧扩展名相同则原地覆盖；不同则写新文件、删旧文件。两种情况都在
库记录更新成功之后才删旧文件——反序会在库写失败时留下一条指向已删文件的记录。

### 7.3 表结构

新增一张表，一个组合一行：

```sql
CREATE TABLE IF NOT EXISTS manual_tests (
    tier_id       TEXT    NOT NULL,
    model         TEXT    NOT NULL,
    -- 相对 manual-tests/ 的文件名，不含目录。
    -- 存相对名而非绝对路径：挂卷在宿主与容器里的绝对路径不同，
    -- 存绝对路径会让一份库换个部署方式就全部指向不存在的位置。
    image_name    TEXT    NOT NULL,
    image_type    TEXT    NOT NULL,
    image_size    INTEGER NOT NULL,
    -- 人工给的一行结论。长度上限在应用层校验（第 8.4 节）。
    conclusion    TEXT    NOT NULL DEFAULT '',
    -- 人工测试发生的日期，存 YYYY-MM-DD 字符串。
    -- 为什么不存 unix 时间戳：它是人填的一个日历日期，没有时刻语义。
    -- 存时间戳就要选一个时区来解释它，而「2026-11-05」在哪个时区都该显示成同一天。
    tested_on     TEXT    NOT NULL,
    -- 对外可见开关。关闭时访客侧完全看不到这条（含图片端点）。
    public_visible INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    PRIMARY KEY (tier_id, model)
);
```

归档到 `internal/store/migrations.go` 的 `Migrations()` 返回值里，与现有迁移同样是幂等 DDL。

**为什么不入 `Override`（settings_revisions）**：覆盖层是一份 JSON 快照，每次保存整存一遍，
且参与 `ApplyOverride` → `validate()` 的全量校验。截图元数据塞进去会有两个后果：一是每次
改任何配置都要把全部截图元数据重新序列化一遍，二是「上传一张图」会产生一条配置变更记录并
触发快照重建，而它跟调度配置毫无关系。这是运行时数据，和 `probe_runs` 同类。

**为什么主键是 (tier_id, model) 而不是自增 id**：一个组合只能有一条，用复合主键让这个约束
由数据库保证，而不是靠每个写入路径各自先查后写。`availability_state` 用的是同一个模式。

### 7.4 文件缺失的处理

库里有行、文件不在（备份只恢复了 db、手工删过文件、挂卷换过）时：

- 读路径（看板 / Settings / 图片端点）统一走一次 `os.Stat`。不存在即**按「这个组合没有
  人工测试」处理**：看板不渲染这块，Settings 那一行标红显示「图片文件缺失」并提供删除入口。
- **不自动删库记录**。那条记录里的结论与日期是人写的，文件可能只是暂时没挂上来；自动删掉
  会在一次挂卷配置失误后永久丢掉所有人工结论。
- 图片端点对缺失文件回 404，与「这个组合没配过」同形（第 8.5 节）。

## 8. 后端接口

全部挂在 `internal/httpapi/` 下，新增文件 `manual.go`（与 `availability.go` 并列）。

### 8.1 读：合并进 overview

不新增公开的列表端点。人工测试数据直接合并进 `GET /api/overview` 的
`tiers[].models[]`，新增一个可选字段：

```go
type comboModelView struct {
    SkipReason string            `json:"skip_reason,omitempty"`
    Model      string            `json:"model"`
    Latest     *RunView          `json:"latest"`
    ManualTest *ManualTestView   `json:"manual_test,omitempty"`  // 新增
}

type ManualTestView struct {
    // ImageURL 指向 8.5 的图片端点，带 v 参数做缓存击穿（见 8.5）。
    ImageURL   string `json:"image_url"`
    Conclusion string `json:"conclusion"`
    TestedOn   string `json:"tested_on"`
    // PublicVisible 只对管理员下发：管理员要在卡上看出「这条当前没对外」。
    // 访客侧根本拿不到不可见的条目，这个字段对他们恒为 true，无意义。
    PublicVisible *bool `json:"public_visible,omitempty"`
}
```

合并逻辑写在 `handleOverview` 里，紧挨现有的 `byCombo` 查最新 run 那段：一次
`ManualTestsAll(ctx)` 全量取回（几百行上限，一次查询），按 `tier_id|model` 建 map，
与骨架对齐时填进去。

**脱敏规则**（必须由服务端执行，不能靠前端不渲染）：
- `isAdmin == false` 时，只有 `public_visible == 1` 且文件存在的条目才下发；其余字段整个
  `manual_test` 不出现。
- `isAdmin == true` 时，全部下发，附 `public_visible` 真值。

为什么合并进 overview 而不新开一个公开端点：看板上这块要和模型卡一起渲染，分开拉会让卡片
先渲染一次再跳一次高度。而且多一个免鉴权端点就多一处要记得加 `publicGate` 与脱敏的地方
（`server.go` 包注释已点明「新增端点时漏掉几乎是必然的」）。

### 8.2 读：管理员总览

```
GET /api/manual-tests          （RequireAdmin）
```

返回全部已配置的条目，每条附 `tier_id` / `tier_name` / `parent_tier_name` / `model` /
`image_url` / `conclusion` / `tested_on` / `public_visible` / `image_missing` / `updated_at`。

`tier_name` 等展示名由服务端从当前快照 `QualityCatalogScopes()` 查出后一并下发，不要让前端
拿 `tier_id` 去跟 overview 的结构二次 join——Settings 页不一定已经加载过 overview。

对于 yaml 里已删除的 scope 或已从清单移除的模型，库里可能残留记录。这些条目**仍要下发**，
标记 `orphan: true`，`tier_name` 回落为原始 id。理由同 `applyTierOverrides` 拒绝孤儿覆盖
的反面：这里不能拒绝（已经存在的数据不该让接口报错），但必须让管理员看见并能删掉它。

### 8.3 写：上传

```
POST /api/manual-tests         （RequireAdmin，multipart/form-data）
  字段：tier, model, conclusion, tested_on, public_visible, image（文件，可选）
```

一个端点承担创建与更新。`image` 省略时只更新文本字段与开关（对应「只改结论」
「只拨开关」两个用例）；此时若该组合尚无记录则回 400。

校验顺序（任一不过即 400，不落任何文件）：

1. `isConfigured(tier, model, true)` —— 只允许配置里声明过的组合。不校验就等于让任何
   管理员误操作在挂卷里塞进任意路径的文件。

   **刻意不照搬 `handleProbe` 的第二道校验**（需求方已确认）。`handleProbe` 额外拒绝
   `SkipReason(model) != ""` 的组合，这里**不拒绝**：Bedrock 组、图片模型、
   `testing_disabled` 的分组恰恰是机器测不了的那些，而「机器测不了所以要人测」正是本功能
   的由来（§1）。这两个入口的规则不一致是有意的，不要「顺手统一」。

   由此产生一个文档其余部分未描述的卡面组合：分数位是「—」+「暂不支持质量检测」标签，
   旁边仍挂人工实测按钮，且访客侧没有趋势线（`Overview.tsx` 对访客隐藏 skip_reason 卡的
   趋势线）。§9.1 的按钮位置规则对这种卡同样适用，不需要特殊分支。
2. `Content-Length` 上限。用 `http.MaxBytesReader` 包裹 `r.Body`，上限
   **5 MiB**，超出回 413。不能只信 `Content-Length` 头——它可以撒谎。
3. 文件内容嗅探：读前 512 字节交 `http.DetectContentType`，必须命中
   `image/png` / `image/jpeg` / `image/webp` 三者之一。**不看客户端文件名后缀，也不看
   客户端送的 Content-Type**，两者都由上传方控制。嗅探出的类型决定落盘扩展名。
4. `conclusion` 去首尾空白后字符数（按 rune 计，不是字节）≤ **120**。超出回 400。
   为什么按 rune：中文结论按字节算 120 只剩 40 字，而卡片上的实际约束是显示宽度。
5. `tested_on` 必须能被 `time.Parse("2006-01-02", …)` 解析，且不得晚于今天（本地时区）。
   未来日期一定是手误，而它会让卡上显示一个还没发生的测试日期。
6. 空 `image` 且库里无记录 → 400。

落盘顺序（这个顺序是必须的）：

1. 写入临时文件 `manual-tests/.tmp-<随机>`，`fsync`，`Close`。
2. `os.Rename` 到目标名。同名覆盖在同一文件系统内是原子的，不会出现读到半张图。
3. 写库（`INSERT … ON CONFLICT(tier_id, model) DO UPDATE`），并用 `RETURNING` 或事务内
   先 `SELECT` 取回**被这次写入替换掉的旧 `image_name`**。
4. 若第 3 步返回的旧文件名与新文件名不同，删那个旧文件。

反序（先写库后落盘）会在落盘失败时留下指向不存在文件的记录。进程在第 2 步后崩溃会留下一个
孤儿图片文件——可接受：它不被任何记录引用，不展示、不计费，下一次同组合上传会覆盖同名文件。
临时文件以 `.tmp-` 开头，图片端点按文件名查找永不会命中它。

**第 3 步必须在同一个事务里拿到旧文件名，不能在上传开始时先查一次**（设计者定，审查时
发现）。两次并发上传同一组合时，「开始时查到的旧名」可能正是另一个请求刚刚写进库的新名，
于是第 4 步删掉的是一个库里正在引用的文件——结果是库里有记录、文件没了，即 §7.4 那个
不一致态，而它是我们自己造成的。

`public_visible` 的默认值：**新建时若未显式传则为 0（不对外）**。刚传一张草稿图直接
上公开面是不可逆的（访客可能已经看到），而多点一次开关是可逆的。更新时未传该字段则保持原值。

### 8.4 写：删除

```
DELETE /api/manual-tests?tier=<>&model=<>    （RequireAdmin）
```

先删库记录，再删图片文件。这个顺序与上传相反，理由同样是「不能留下指向不存在文件的记录」：
先删文件后删库，中途失败就是库里挂着破图引用；先删库后删文件，中途失败只是多一个孤儿文件。

文件已不存在时照常删库记录并回 200（幂等）。

### 8.5 图片端点

```
GET /api/manual-tests/image?tier=<>&model=<>&v=<updated_at>
```

**必须挂 `publicGate`**，并在 handler 内对非管理员做**两道**判定，任一不过即 404
（不是 403，理由同 `publicGate` 注释：403 等于确认「这里有东西但不给你看」）：

1. 该条记录的 `public_visible == 1`。
2. `isConfigured(tier, model, false)` 为真。

**第 2 道不能省**（设计者定，审查时发现）。`isConfigured` 对访客还要过
`Group.PubliclyVisible(model)`，而 `tierSkeleton` 会对访客整段丢掉 `Disabled` /
`PublicHidden` 的分组。只判第 1 道会出现：某分组被设成 `public_hidden` 之后，访客在看板上
已经完全看不到这个组合，但只要那条记录的 `public_visible` 还是 1，图片端点照样对外吐图。
分组级可见性与条目级开关是两个独立的闸门，这里必须同时过。

反过来，**管理员不走这两道判定**：§8.2 要求管理员能看见并删掉 orphan 条目（yaml 已删的
scope / 已移出清单的模型），而那些条目的 `isConfigured` 必定为假。

不用静态文件服务直接暴露 `manual-tests/` 目录：那样一来可见性开关就形同虚设——文件名是
`sha256(tier+model)` 的确定值，知道组合名就能算出来，关掉开关的图仍可被直接拉取。这正是
第 4 节列的反目标之一。

响应用 `http.ServeContent`（而非 `ServeFile`，因为我们要自己定 name 与 modtime）：
- `Content-Type` 取库里的 `image_type`，不重新嗅探（已在上传时验过）。
- `Cache-Control: private, max-age=31536000, immutable`。可以这么激进是因为 URL 带了
  `v=<updated_at>`：替换图片必然改 `updated_at`，于是 URL 变化、旧缓存自然失效。
  `private` 是必须的：不可见的图不该被任何共享缓存（CDN / 反代）存下来。
- `X-Content-Type-Options: nosniff`。我们吐的是用户上传的字节，不加这个头就把
  「浏览器按内容猜类型」这条路留给了一个绕过第 8.3 节嗅探校验的可能。
- 文件不存在 → 404。

`v` 参数不参与任何逻辑判断，只用于缓存键。缺失也正常服务。

### 8.6 路由注册

`internal/httpapi/server.go`：

```go
// 公开读端点（内容按角色脱敏，整体受 public.enabled 约束）
mux.Handle("GET /api/manual-tests/image", s.publicGate(http.HandlerFunc(s.handleManualTestImage)))

// 仅管理员
mux.Handle("GET /api/manual-tests", auth.RequireAdmin(http.HandlerFunc(s.handleManualTests)))
mux.Handle("POST /api/manual-tests", auth.RequireAdmin(http.HandlerFunc(s.handleManualTestSave)))
mux.Handle("DELETE /api/manual-tests", auth.RequireAdmin(http.HandlerFunc(s.handleManualTestDelete)))
```

注意 `GET /api/manual-tests` 与 `GET /api/manual-tests/image` 在 Go 1.22 ServeMux 下是两条
独立精确路由，不冲突。

## 9. 前端

### 9.1 看板模型卡（`web/src/pages/Overview.tsx`）

**卡面只多一个按钮，图在弹窗里看。**

`ModelCard` 的 `mcard-score-wrap`（大号总分 + 判定标签那一行）里，在判定标签之后加一个
小按钮，文字「人工实测」。点击开一个 Modal 展示截图。

渲染条件：`view.manual_test` 存在。不存在时**不渲染任何东西**，卡片与现在逐像素一致。

#### 为什么不在卡里常驻缩略图

初版设计是在趋势折线下方放一块常驻的「缩略图 + 结论 + 日期」。审查时发现它站不住，
需求方拍板改为按钮：

1. **会撑高同行的其他卡。** `.model-grid` 是 `repeat(4, …)` 的 grid，没有 `align-items`，
   默认 `stretch`；`.mcard` 是 flex 列且 `.mcard-trend` 带 `margin-top: auto`
   （`web/src/styles/theme.css`）。一张卡多出约 140px，同行另外三张会一起变高、趋势线被推
   到底、上方留出空白——正是 §4 第 3 条反目标。而配过的组合只有个位数到几十条，四列布局下
   几乎每个有配置的行都会这样。
2. **访客要下载全部原图。** 常驻 `<img>` 指向原图（上限 5 MiB/张），配 10 个组合的单页
   最多 50 MB，而嵌入页还每 5 分钟自刷一次。避开它就要服务端生成缩略图，那需要给这个服务
   加一个图像解码依赖（Go 标准库不能解 webp，现在全部直接依赖只有三个），或者反过来砍掉
   webp 支持。
3. **长图在 72px 的槽里看不见内容。** §3 明确的用法是「多道题拼成长图」，这种图恰恰是
   缩略图最无力表达的。

按钮方案把三个问题一起消掉：卡高不变、原图只在点开时下载、长图在 Modal 里能看全，
且不需要任何新依赖。

#### 按钮的视觉约束

- **不得复用 `score-*` / `st-*` 那套随分数变色的配色。** 它紧邻判定标签
  （official / reversed 这类），而那一行现在整体是「机器评级」的语义。套上同样的绿/黄/红
  会被读成评级的一部分，而人工实测没有分数（§4 反目标第 5 条）。用中性色的 text button
  或 outline button。
- 管理员且 `public_visible === false` 时，按钮上要带出「未对外」的提示（按钮文字后缀或一个
  小圆点 + `title`）。管理员必须能在看板上一眼看出哪些配了但没开，不必逐个点开。
- 按钮不占独立行，与判定标签同行；该行原本可能已有两个元素，窄屏下允许折行，但折行不改变
  卡片的最小高度。

#### Modal 内容

自上而下：
- 标题：模型名 + 「人工实测」。
- 一行结论（完整显示，不省略）。
- 日期，`muted` 样式。
- 截图。宽度撑满 Modal，`max-height` 约 70vh + 纵向滚动——长图是主力用例，不能按比例缩到
  看不清。需要放大看细节时用 antd `Image` 的 preview（它自带缩放与拖拽，不要自己写）。
- `alt` 必须有实义内容：`` `${model} 人工实测结果截图` ``，不能是空串或「图片」。

Modal 只在点开时才挂载 `<img>`（antd `Modal` 默认 `destroyOnClose` 为 false，要显式设成
true 或用条件渲染），否则原图会在页面加载时就全部拉取，第 2 条理由白费。

### 9.2 卡片上的上传入口

管理员模式下，`mcard-top` 里现有的「立即深测」雷电按钮旁加一个上传按钮
（图标用 `PictureOutlined` 或 `UploadOutlined`）。这是独立于 §9.1 查看按钮的入口：
查看按钮只在已配置时出现且双角色可见，上传按钮恒在且仅管理员可见。

已有配置时，§9.1 的查看 Modal 里也给管理员一个「编辑」入口指向同一个表单，省得关掉再去
卡角找上传按钮。

点开一个 antd `Modal`，表单四项：
- 图片（antd `Upload`，`beforeUpload` 返回 `false` 自己管文件，不走 antd 的自动上传）。
  已有图时显示当前图作为预览，提示「重新选择将替换当前截图」。
- 结论（`Input`，`maxLength={120}`，`showCount`）。
- 测试日期（`DatePicker`，默认今天，`disabledDate` 禁掉未来）。
- 对外展示（`Switch`，新建时默认关）。

已有记录时 Modal 底部多一个「删除」按钮，走 `Popconfirm` 二次确认
（与 `handleAvailabilityGroupPurge` 在前端的处理方式一致，那个也是不可逆操作）。

保存成功后调一次 `load()` 刷新看板。不要只改本地 state——`image_url` 的 `v` 参数由服务端
按新的 `updated_at` 生成，本地拼不出来，拼错就会继续显示旧图的缓存。

### 9.3 Settings 区块

`web/src/pages/Settings.tsx` 现在是三个 Tab（`quality` / `avail` / `history`）。
新增第四个 Tab `manual`，标签「人工实测」，内容抽到
`web/src/pages/settings/ManualTestSection.tsx`（与现有 `AvailabilitySection.tsx` 并列）。

这个区块是一张表，**只列已配置的条目**：
- 列：档位（分组模式下显示 `父档位 / 分组`）、模型、缩略图、结论、测试日期、
  对外开关、最后更新、操作。
- 对外开关直接在表里拨，拨完立即生效。走 §8.3 的 `POST`（省略 `image` 字段），
  不新增 PATCH 路由。这与 Tab 内其他配置项的「改完统一保存」不同——需要在表头注明
  「此页改动立即生效，不需要保存」，否则管理员会以为拨了开关还没提交。
- 操作列：编辑（开同一个 Modal）、删除（`Popconfirm`）。
- `image_missing` 为真的行整行标警示色，缩略图位置显示「图片文件缺失」，结论与日期照常
  显示（它们还有价值），只给删除入口。
- `orphan` 为真的行（yaml 已删的 scope / 模型）同样标出，提示「该组合已不在配置中」，
  只给删除入口。

Settings 这张表是**唯一**出现缩略图的地方（条目数个位数到几十、仅管理员可见，§9.1
那两条反对理由在这里都不成立）。缩略图直接用 §8.5 的原图 + CSS 限高即可，同样不需要
服务端派生。

为什么只列已配置的：按现有 `probe.yaml` 的规模，组合数是几百个，全列出来会把真正配过的
那几条淹掉。新增走「添加」按钮 → 一个带搜索的组合选择器（档位 Select + 模型 Select，
数据取 `GET /api/config` 的骨架），选完开同一个 Modal。

空状态文案要说清这是正常的：「尚未为任何模型配置人工实测结果」，不要用「暂无数据」。

### 9.4 类型与 API 封装

- `web/src/lib/types.ts`：新增 `ManualTestView`，并给 `ComboModel` 加
  `manual_test?: ManualTestView`。
- `web/src/lib/api.ts`：新增 `fetchManualTests()` / `saveManualTest(formData)` /
  `deleteManualTest(tier, model)`。上传走 `FormData`，**不要**给它手设
  `Content-Type`——浏览器要自己填 multipart boundary。

### 9.5 i18n

这个服务的前端用 `testingI18n`（`web/src/lib/testing-i18n.ts`）。新增的面向访客的文案
（「人工实测」、「未对外」、结论为空时的占位）走同一套 `t()`，key 用英文源串，与现有
用法一致。管理侧（Settings、Modal）的文案沿用该页现状——那一片目前是中文硬编码，
本次不顺手改（§13 的「只改必须改的」）。

### 9.6 不受公开回溯窗口约束

`public.retention_days`（现为 90 天，经 `retentionFloor` 作用于访客侧的全部 run 查询）
**不作用于人工实测**。需求方已确认：开关开着就一直展示，过期了由人自己去关或重传。

为什么：机器检测是自动产生的连续流，90 天窗口防的是「拿一条很旧的自动记录当现状」；
人工实测是人主动放上去的一张名片，它什么时候该下架是人的判断。自动过期会制造一类
很难排查的现象——管理员明明传了、开关也开着，访客侧却什么都没有。

实现上即：`handleOverview` 的人工实测合并分支不调 `retentionFloor`，
`/api/manual-tests` 不下发任何「已过期」标记，Settings 表格也不为此加提示。

## 10. 实施中会牵动的既有签名

`Server` 目前拿不到任何文件系统路径，`Store` 也没保留 dbPath。图片目录要从
`cmd/cctest-probe` 里读到的 `CCP_DB_PATH` 推导（§7.2）后透给 handler，故
`NewServer` / `NewServerWithStatic` 要多一个参数（或收进一个小的 options 结构）。
这会牵动现有的 httpapi 测试文件，改动是机械的但不要漏。

## 11. 测试

按 `AGENTS.md` 的后端测试要求：`require` 做 setup 与致命断言，`assert` 做值检查，
表驱动、确定性输入输出。新增 `internal/httpapi/manual_test.go` 与
`internal/store/manual_test.go`（或并入现有 store 测试文件）。

必须覆盖的契约（这些是真实回归面，不是覆盖率）：

1. **可见性脱敏**：`public_visible = 0` 的条目，非管理员请求 `/api/overview` 时
   `manual_test` 字段不出现；管理员请求时出现且 `public_visible` 为 `false`。
2. **图片端点越权（条目级）**：非管理员 GET 一条 `public_visible = 0` 的图片 → 404
   （断言是 404 而不是 403，这是第 8.5 节的明确决定）。
3. **图片端点越权（分组级）**：一条 `public_visible = 1` 的记录，其所属分组被设成
   `public_hidden`（或 `disabled`，或模型在 `hidden_models` 里）→ 非管理员 GET 图片
   仍回 404，而管理员能正常取到。这是 §8.5 第 2 道判定的专项回归。
4. **`public.enabled = false` 时**，非管理员请求图片端点 → 404（`publicGate` 生效）。
5. **类型嗅探**：上传一个内容为 `#!/bin/sh` 但文件名为 `a.png`、`Content-Type` 为
   `image/png` 的请求 → 400，且 `manual-tests/` 目录下不新增任何文件。
6. **尺寸上限**：超过 5 MiB 的请求体 → 413，目录不新增文件。
7. **未配置组合**：`tier`/`model` 不在 `QualityCatalogScopes()` 里 → 400。
8. **允许 skip_reason 组合**：一个 `SkipReason` 非空的组合（如图片模型）上传 → **成功**。
   这条是 §8.3 第 1 条那个「刻意不照搬 handleProbe」决定的专项回归，没有它，后人会
   「顺手统一」两处规则。
9. **结论长度按 rune 计**：121 个中文字符 → 400；120 个中文字符 → 成功。
10. **未来日期** → 400。
11. **替换上传**：换一种扩展名重新上传后，旧文件不存在、新文件存在、库里 `image_name`
    指向新文件、`updated_at` 变大。
12. **文件缺失降级**：库里有行但文件被删后，`/api/overview`（管理员与访客两种角色）
    都不下发该 `manual_test`，`/api/manual-tests` 下发且 `image_missing` 为真，
    图片端点 404。
13. **删除幂等**：对不存在的组合 DELETE → 200。
14. **不污染评分**：有 `manual_test` 的组合，其 `latest.total_score` 与
    `latest.verdict_key` 与无 `manual_test` 时完全一致。
15. **不受回溯窗口约束**：`tested_on` 为一年前、`public.retention_days = 90` 时，
    访客仍能拿到该 `manual_test` 与其图片（§9.6）。

前端：`web/` 目录目前没有测试设施，本次不引入。验证方式是
`cd cctest-probe/web && bun run build`（类型检查随构建执行）+ 用 `ccp-dev.sh` 起本地环境
人工走一遍四条路径（上传 / 改结论 / 拨开关 / 删除），其中拨开关要在未登录窗口确认
访客侧的出现与消失。

## 12. 留给实施者的决定

以下没有规定，按项目既有风格定即可：

- 卡上那个按钮的具体尺寸与中性配色、Settings 缩略图高度、「未对外」提示的呈现方式
  ——跟着 `web/src/styles/*.css` 现有变量体系走。
- 查看 Modal 的宽度。
- `ManualTestSection.tsx` 的表格是否分页（条目数预计个位数到几十，大概不需要）。
- store 层方法命名与文件归属（新建 `internal/store/manual.go` 还是并入现有文件）。
- 上传 Modal 是否在选图后做客户端预压缩（不要求；服务端已有 5 MiB 闸门）。
- 临时文件的随机名生成方式。
- 图片目录怎么透给 `Server`（多一个参数 / options 结构 / 让 `Store` 保留 dbPath）。

以下是本次由设计者（非需求方）拍定、实施时若有更好理由可改但要说明：

- 5 MiB 上限与 120 rune 结论上限这两个具体数值。
- `tested_on` 存字符串而非时间戳。
- 图片目录从 `CCP_DB_PATH` 推导而不新增环境变量。
- 图片端点对非管理员加第二道 `isConfigured` 判定（§8.5）。
- 落盘第 3 步在事务内取旧文件名（§8.3）。
- 补 `X-Content-Type-Options: nosniff`（§8.5）。
- Settings 的开关复用 POST 而不新增 PATCH 路由（§9.3）。

## 13. 一个已知的运维缺口

§7.1 用「`probe.db` 的备份体积可预测」论证图存文件，但这个仓库里目前**没有任何备份
流程**：k8s 用 hostPath，`.cnb.yml` 只管构建推镜像。所以 §7.4 设想的那个「只恢复了库、
没恢复图」的不一致态，现在没有对应的运维文档可以更新。

这不阻塞实施（§7.4 的降级逻辑本身就是为了让这种态可见且可修），但本功能第一次让
「挂卷里除了 db 还有要一起备份的东西」成为事实，值得记一笔。

## 14. 对既有行为的影响

- `GET /api/overview` 的响应多一个可选字段。老前端忽略未知字段，兼容。
- `probe_runs`、`availability_*`、`settings_revisions` 四张表与全部既有端点行为不变。
- 调度器、cctest 客户端、计费与 credit 消耗完全不涉及——本功能不发起任何上游请求。
- 新增一张表与一个磁盘目录，两者都在已有的 `/app/data` 挂卷内，部署配置无需改动。
- `Dockerfile` 不需要改：目录由服务启动时 `os.MkdirAll` 创建（与 `store` 现在创建 db
  父目录的做法一致）。
- 未配置人工实测的模型卡与现在逐像素一致（§9.1 的按钮方案换来的正是这一条）。
- `NewServer` / `NewServerWithStatic` 签名变化，牵动现有 httpapi 测试（§10）。


