# 关联系统站点初始种子配置 — 设计文档

- 日期：2026-07-14
- 范围：ops-site「数据源设置 → 关联系统」初始站点种子化
- 方案：内嵌 YAML + 外部可覆盖，启动时整表空才 seed（Ideate 方案 A）

## 1. 背景与问题

ops-site 的「数据源设置」有三类数据源：运营站点、上游站点、**关联系统**（linked sites，无凭据明文书签）。关联系统站点存于 SQLite `ds_linked_sites` 表，数据仅来自两条途径：

1. 一次性迁移旧 `portal.db`（`migrateLinked`）；
2. 页面手动增删改（`linkedHandler` CRUD）。

现状**没有内置初始值**：全新部署或旧库为空时，关联系统列表是空的，需要人工逐条录入 10 个固定站点。本设计引入一份可维护的配置文件，在关联表为空时自动灌入这 10 个站点。

## 2. 目标与非目标

### 目标
- 提供一份可维护的关联站点初始清单（10 条）。
- 全新部署 / 关联表为空时，启动自动灌入。
- 初始值可通过外部文件覆盖，无需重编译即可调整。

### 非目标（YAGNI）
- 不新增 `status`/预下线字段（预下线以文本拼进 `name`）。
- 不改前端 UI。
- 不改 `LinkedSite` 模型、不动 `migrateLinked` 逻辑。
- 不做去重 / 增量补齐 / 更新语义：表非空即整体跳过。

## 3. 关键决策（已与用户确认）

| 决策点 | 结论 |
|--------|------|
| 配置角色 | 启动时 seed 兜底：仅首次/表空填充，之后以 DB 为准，页面 CRUD 照常 |
| seed 触发粒度 | `ds_linked_sites` 整表为空才 seed；有任意一行（含迁移旧数据）即跳过 |
| 预下线标记 | 直接拼进 `name`（如 `原东京号池<预下线>`），不加状态字段 |
| 配置格式/位置 | 包内 `//go:embed` YAML；env `OPS_LINKED_SEED` 指外部文件可覆盖 |
| region/icon | 按地域推断填 region；icon 全留空 |
| 非法 region | 记 warn 但仍写入，不因单条 region 错导致整批失败 |
| 实现结构 | 方案 A：独立 `SeedLinked`，serve.go 在 `Migrate` 后显式调用 |

## 4. 配置文件

新增 `internal/feature/datasource/linked_seed.yaml`，`//go:embed` 编进二进制。

region 白名单：北京 / 新加坡 / 东京 / 弗吉尼亚（可空）。推断规则：中国节点→北京；美国节点(47.237.x / 43.112.x)→弗吉尼亚；新加坡号池按名字→新加坡；业务站(lingmiaoai / zyapi)→留空。

```yaml
# 关联系统站点初始种子。仅在 ds_linked_sites 整表为空时灌入（见 seed_linked.go）。
# 可用 env OPS_LINKED_SEED 指向外部 YAML 覆盖本文件。
sites:
  - { name: "NewAPI-灵妙业务站", url: "https://api.lingmiaoai.com",           region: "",      sort: 1 }
  - { name: "NewAPI-智源业务站", url: "https://zyapi.xmsxb.com",              region: "",      sort: 2 }
  - { name: "中国主站",          url: "http://39.105.49.169:30000",           region: "北京",    sort: 3 }
  - { name: "国际主站",          url: "http://47.237.184.87:30000",           region: "弗吉尼亚", sort: 4 }
  - { name: "中国CCH",           url: "http://39.105.49.169:30023",           region: "北京",    sort: 5 }
  - { name: "国际CCH",           url: "http://47.237.184.87:30023",           region: "弗吉尼亚", sort: 6 }
  - { name: "新加坡号池",         url: "http://47.237.184.87:30080/dashboard", region: "新加坡",   sort: 7 }
  - { name: "新北美号池",         url: "http://43.112.73.243:30080/dashboard", region: "弗吉尼亚", sort: 8 }
  - { name: "原东京号池<预下线>",  url: "https://kiro.tokyo.lingmiaoai.com",    region: "东京",    sort: 9 }
  - { name: "原北美号池<预下线>",  url: "https://kiro.us.lingmiaoai.com",       region: "弗吉尼亚", sort: 10 }
```

推断待核实点（region 仅为标签，不影响连接）：
- 47.237.x / 43.112.x 美国节点统一归「弗吉尼亚」（白名单里唯一美国地域）；若实际机房不同可留空或改。
- 新加坡号池 URL 与国际主站同 IP（47.237.184.87），按名字填「新加坡」。

## 5. seed 实现

新增 `internal/feature/datasource/seed_linked.go`。

```go
//go:embed linked_seed.yaml
var linkedSeedYAML []byte

type linkedSeedFile struct {
    Sites []struct {
        Name   string `yaml:"name"`
        URL    string `yaml:"url"`
        Region string `yaml:"region"`
        Icon   string `yaml:"icon"`
        Sort   int    `yaml:"sort"`
    } `yaml:"sites"`
}

// SeedLinked 在 ds_linked_sites 整表为空时，用内置/外部 YAML 灌入初始关联站点。
// 表非空即跳过（含迁移来的旧数据、用户已建数据）。失败仅记日志，不阻塞启动。
func SeedLinked(dst *datasourcestore.Store, logger *slog.Logger)
```

流程：
1. `dst.ListLinked()` → 非空则 return（整表空才 seed）。
2. 载入 YAML：env `OPS_LINKED_SEED` 有值且文件可读 → 用外部；读失败 → warn 后回退内嵌；否则用内嵌 `linkedSeedYAML`。
3. `yaml.Unmarshal` 解析 `sites`；失败 → error 后 return（不写入）。
4. 在单个 `dst.WithTx` 事务内逐条 `CreateLinkedTx`：icon 缺省空串；region 走 `normalizeRegion`，非法值记 warn 但仍以原值写入。
5. 成功记 info：`linked seed done, count=N`。

YAML 库用 `goccy/go-yaml`（与 modeltest / benchmark 一致）。region 校验复用同包 `normalizeRegion`。事务写法对齐 `migrateLinked`（`WithTx` + `CreateLinkedTx`），任一行失败整体 rollback。

## 6. 挂载点

`cmd/ops-site/serve.go`，现有迁移调用之后：

```go
if err := datasource.Migrate("data", ds, []byte(secret), slog.Default()); err != nil {
    return shell.Deps{}, nil, fmt.Errorf("datasource migrate: %w", err)
}
datasource.SeedLinked(ds, slog.Default()) // 迁移后若关联表仍空则灌内置种子
```

放在 `Migrate` 之后，保证旧 `portal.db` 数据先搬完再判空——迁移来的旧数据存在时种子不会覆盖。

## 7. 测试（seed_linked_test.go，testify，deterministic）

复用 `datasourcestore` 测试建库 fixture，显式初始化临时 SQLite。

1. `TestSeedLinked_EmptyTable_SeedsAll`：空库 seed → `ListLinked()` 得 10 条；精确校验第 1 条 name/url/region/sort 与第 10 条（`原北美号池<预下线>` 拼进 name、sort=10）。
2. `TestSeedLinked_NonEmptyTable_Skips`：预插 1 条自定义 → seed → 仍只 1 条，内置未灌入。
3. `TestSeedLinked_ExternalOverride`：`OPS_LINKED_SEED` 指临时 YAML（2 条）→ 空库 seed → 得那 2 条。
4. `TestSeedLinked_ExternalUnreadable_FallsBackToEmbedded`：`OPS_LINKED_SEED` 指不存在路径 → 回退内嵌 → 得 10 条。
5. `TestSeedLinked_InvalidYAML_NoPanic`：外部坏 YAML → 不 panic、不写入（表保持空）。

## 8. 影响面

- 新增文件：`linked_seed.yaml`、`seed_linked.go`、`seed_linked_test.go`。
- 改动文件：`cmd/ops-site/serve.go`（+1 行调用）。
- 数据库：无 schema 变更（复用现有 `ds_linked_sites`）。
- 前端：无改动。
- 兼容性：旧库有数据的部署不受影响（表非空跳过）；仅空库/全新部署自动获得 10 条初始站点。

## 9. 回滚

删除 `SeedLinked` 调用即回到旧行为。已 seed 的数据可在页面手动删除；因触发条件是"整表空"，删空后重启会再次 seed（符合预期）。
