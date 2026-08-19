# 报错监控（errmon）交接记录

> 用途：换会话后快速接手本功能的开发与调试。
> 分支：`feat/errmon-event-aggregation`（基于 `main`，**尚未提交**）
> 设计文档：`docs/superpowers/specs/2026-08-04-errmon-event-aggregation-design.md`
> 日期：2026-08-04

## 一、当前状态

功能已实现并跑通真实数据，**代码未提交**。

| 项 | 结果 |
|---|---|
| `go build ./...` | 通过 |
| `go vet ./...` | 通过 |
| errmon 测试 | 通过，覆盖率 78.1% |
| 全量回归 | 仅 `benchmark/internal/prompts` 的 `TestStuff_ConvergesToTarget` 失败 |

那个 benchmark 失败**先于本分支存在**，与本次改动无关：已在 `main` 上单独复现过，
该包最后一次改动是 `89577fd8a`（早于本分支），本次未碰该包。

真实数据验证：从「智源业务站」回溯 3 天拉回 **456 条报错日志**，归集成 **12 个事件**
（公共故障档 5 个、用户侧档 7 个）。

## 二、需求确认过程（决策依据）

用户最初给了两份冲突的文档：`异常事件监控与跨站追溯-功能设计V1.0.md`（五档合并键）
与 `渠道质量-v3/需求说明`（IP+令牌+status+channel 连续合并）。用户明确要求简化，
最终选定方案如下（均经用户确认）：

| 决策点 | 选定 | 备选（未采纳） |
|---|---|---|
| 合并键 | **两档折中** | 全用户+令牌 / 全渠道维度 / 照抄五档 |
| 错误特征 | **只用 status_code** | error_code + 报错内容归一化 |
| 采集方式 | **定时轮询拉取** | 业务站主动推送 |
| 去重统计 | **实时 COUNT(DISTINCT)** | 增量维护计数列 |

### 为什么是两档而不是一档

用户最初说「按用户+令牌+报错合并」，但这与「详情里显示有几个用户受影响」矛盾 ——
键里带了 `user_id`，一个事件就只会有一个用户，`user_count` 恒为 1。

故拆两档：

```
status_code >= 500  → public|{station}|{channel_id}|{model}|{status}   （不含用户）
其余                → user|{station}|{username}|{token_id}|{status}     （含用户+令牌）
```

公共档剔除用户维度，一个渠道挂了所有受影响用户落进同一事件；用户侧档才加用户，
因为 Token 失效、余额不足、被风控这类问题天然只影响一个人。

## 三、关键实现决策（改代码前必读）

以下每条都是踩过或验证过的，改动前请确认清楚：

1. **拉取用 `LogList` 而非 `ErrorLogList`**
   `ErrorLogList`（`internal/shell/upstream/client.go:243`）只解析 8 个字段，
   丢掉了 `TokenID` / `TokenName` / `IP` / `RequestID` / `UpstreamRequestID`,
   而这些正是合并键与链路追溯必需的。`LogList` 解析全部 19 个字段且支持双时间边界。

2. **`status_code` 藏在 `logs.other` 的 JSON 里**，不是独立列。
   解析见 `model.go` 的 `parseStatusFromOther`（与 `logdegrade` 同一套做法）。

3. **拉取窗口左边界不加 1 秒偏移**
   用游标原值，靠 `(station_id, src_log_id)` 唯一索引兜同秒重复。
   加偏移会漏掉同一秒内的多条日志。

4. **右边界回退 10 秒**（`ingestLagSec`）
   上游日志落库有延迟，掐到 `now` 会让"刚发生但尚未写入上游库"的日志被永久跳过
   （下一轮的 `from` 已越过它）。

5. **「只归入未处理事件」靠部分唯一索引，不靠应用层加锁**
   ```sql
   CREATE UNIQUE INDEX uq_event_open ON error_event(merge_key) WHERE status='unhandled'
   ```
   事件处置后自动脱离该索引，同键新事件即可创建。改回未处理时若同键已有未处理事件，
   索引会拒绝，接口返回 409。

6. **业务站 = `IsMain == false`**
   为此给 `station.Registry` 加了 `BusinessStations()`（`MainStations()` 的补集）。
   这是动横切外壳，但只是纯读方法、不改既有行为。

7. **趋势/分布图是纯 CSS**，不引图表库 —— 保持 ops-site 零前端构建链的架构约束。

## 四、改动清单

### 新增

```
internal/feature/errmon/           # 7 个 .go + 5 个 ui 文件 + 5 个 _test.go
docs/superpowers/specs/2026-08-04-errmon-event-aggregation-design.md
docs/errmon-handover.md            # 本文件
internal/shell/station/business_stations_test.go
```

### 修改

| 文件 | 改动 |
|---|---|
| `cmd/ops-site/serve.go` | 注册 feature + `errmon.NS` migrations |
| `cmd/ops-site/integration_test.go` | 有状态 feature 守卫名单加 `{"errmon","error_event"}` |
| `internal/shell/server/group.go` | 导航分组 `"errmon": groupMonitor` |
| `internal/shell/station/registry.go` | 新增 `BusinessStations()` |
| `.env.example` | 新增 `OPS_ERRMON_POLL_SEC=60` |
| `CHANGELOG.md` | 新增条目 |

用户在本分支期间**另外自己改了 `userbalance`**（已禁用令牌 status=2 不纳入余额监控采集），
那部分不是本功能的改动，但和 errmon 一起在同一工作区里。

## 五、本地调试环境

Go 工具链**未安装在本机**，全部构建测试走 Docker：

```bash
# 构建 / 测试（注意：必须在 ops-site 目录，且要挂仓库根，因 go.mod 有 replace ../）
docker run --rm -v //d/new-api://src -v ops-gocache://go/pkg/mod -w //src/ops-site \
  -e GOFLAGS=-mod=mod -e GOPROXY=https://goproxy.cn,direct \
  golang:1.25 sh -c "go build ./... && go vet ./... && go test ./internal/feature/errmon/... -cover"

# 构建镜像（必须 cd 到 ops-site，否则会误用仓库根的主站 Dockerfile）
cd /d/new-api/ops-site && docker build -t ops-site:errmon-test .

# 启动容器
source /tmp/errmon-keys.txt   # 若已丢失，用 openssl rand -hex 32 重新生成两个密钥
docker run -d --name ops-errmon-test -p 3002:3002 \
  -v //d/new-api/ops-site/data-errmon-test://app/data \
  -e OPS_SITE_MODE=dev -e OPS_SITE_PORT=3002 \
  -e OPS_ADMIN_USER=ops -e OPS_ADMIN_PASSWORD=ops12345 \
  -e OPS_SESSION_KEY="$SESSION_KEY" -e OPS_SECRET_KEY="$SECRET_KEY" \
  ops-site:errmon-test
```

访问 http://localhost:3002 → `ops` / `ops12345` → 菜单「监控 → 报错监控」

**注意**：更换 `OPS_SECRET_KEY` 会导致已入库的数据源令牌无法解密，需在页面重填。
测试数据目录 `data-errmon-test/` 不在 git 里。

### 已配置的数据源

| 站点 | id | 类型 |
|---|---|---|
| 智源业务站 | 1 | 业务站（未勾主站）→ errmon 会拉 |
| 国际主站 | 2 | 主站 → 排除，只在链路追溯时实时查 |

数据源令牌是 new-api 的**管理员 Access Token**（`users.access_token` 字段），
不在任何 env / configmap 里，只能在 new-api Web 界面「个人设置」生成
（前端调 `GET /api/user/token`，见 `controller/user.go:348`）。
配置时还需填该账号的 UID —— `middleware/auth.go:116` 会校验
`New-Api-User` 头必须等于 token 所属用户 id，不匹配直接 401。

## 六、排查过的问题（避免重复踩）

**`Unauthorized, invalid access token`（已解决，非令牌问题）**
日志里 errmon 报 `station=3` 令牌无效，我一度误判为用户令牌配错。
实际原因：站点注册表里有一条已废弃的 id=3 记录，带着失效令牌。
用 `logaggr` 打同一个 `station=3` 也返回 `station not found`，交叉验证后确认。
重启容器让 registry 从 DB 重载后消失。
**教训：站点相关报错先用 `/api/stations` 核对注册表实际内容，再看令牌。**

**`dashboard: ip_forbidden`（不影响 errmon）**
容器出口 IP 不在 new-api 全局白名单。dashboard 走的接口受限，
errmon 用的 `GET /api/log/` 不受影响。

**误用主站 Dockerfile（两次）**
shell 工作目录会重置到仓库根，此时 `docker build .` 构建的是主站 new-api 的
Dockerfile（用腾讯云内网源，本机访问不到会失败）。**每次构建前先 `cd ops-site`。**

## 七、真实数据暴露的待确认点

### 1. 429 是否应按令牌拆分（待用户拍板）

事件 #1（429，8 条）与 #10（429，56 条）是同一用户、同一状态码，但因 `token_id`
不同拆成了两个事件。这符合当前用户档规则（键含 `token_id`），理由是可能只有某个
令牌配额有问题。但 429 是限流，通常是用户级而非令牌级。

若要合并，把 `model.go` 的 `mergeKeyOf` 用户档分支去掉 `token_id`。

### 2. 多用户聚合效果尚未验证

所有 12 个事件的 `user_count` 都是 1 —— 该业务站目前实际只有一个用户在跑。
「公共档剔除用户维度」的价值要等多用户场景才能验证。当前数据下它的实际作用是把
同渠道同模型的 500 错误聚成一条卡片而非 92 张。

### 3. `IP=0` 的事件

事件 #11 的 `ip_count` 为 0，说明那批日志 `ip` 字段为空。
去重统计跳过空值的逻辑正常工作（没把"无数据"算成 1 个 IP）。

## 八、下一步

1. 用户确认 429 是否按令牌拆分（见上）
2. 提交代码（用户尚未要求 commit）
3. 若要提 PR：`origin` 指向 `cnb.cool`，按项目约定须用 `git-cnb-pr` skill，
   并使用 `.github/PULL_REQUEST_TEMPLATE.md` 模板。
   当前 git user 是「郑晓旭」（仓库历史 7 次提交，主力是 `chb` 的 344 次），
   按项目 Rule 8 属非核心开发者，**PR 正文需声明代码为 AI 辅助生成**。
