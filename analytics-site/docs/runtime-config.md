# Analytics Site 统一在线配置中心

## 初始化与优先级

升级后默认由程序加载稳定配置目录：Compose/K8s 示例为 `/data/.runtime-config`，也可部署时显式指定 `ANALYTICS_CONFIG_DIR`。目录必须由运行 UID 所有、权限 0700、不可为符号链接。不要指向某个活动快照或 .restore-staging。首次启动从原有活动目录 settings.json / currency.json 导入已有设置并写迁移记录，之后不再读取旧配置文件。未改过的字段仍使用环境变量和内置默认值。

优先级：内置默认 → 环境变量/Secret → Portal 保存覆盖；模式、安全确认、来源站点 ID、稳定目录、监听端口、硬资源，以及 `ANALYTICS_CONFIG_LOCKED` 指定字段由部署层强制锁定。重置字段删除 Portal 覆盖值，不会改变宿主环境。配置版本与数据快照版本完全独立。

### PG 维护的最短配置路径（交接版）

在线 PG 写维护由部署层控制，Portal 不能替代部署配置。接手部署时，只需先确认下面四个直接相关的环境变量；它们都属于 deployment 组、显示为“部署锁定”，修改后必须重启 **analytics-site** 才会读取：

| 环境变量 | 应填内容 | 作用与生效方式 |
| --- | --- | --- |
| `ANALYTICS_PG_MAINTENANCE_ENABLED` | `1`（默认）或紧急关闭时 `0` | 是否提供在线执行入口；设为 `0` 只关闭写维护，普通诊断仍可查看；重启生效 |
| `ANALYTICS_PG_MAINTENANCE_ORIGIN` | 例如 `https://analytics.example.com` | 允许提交维护授权的浏览器 Origin，必须与同事实际打开页面的协议、域名、端口完全一致，不带路径或结尾斜杠；为空时仍可诊断，但执行入口会保持锁定；重启生效 |
| `ANALYTICS_PG_MAINTENANCE_TRANSPORT` | `verify-full`（推荐）或经过审批的 `trusted-private-network` | PG 连接信任方式；默认校验证书与主机名；重启生效 |
| `ANALYTICS_INSECURE_HTTP` | `0`（在线维护必须如此） | 禁止非安全 Cookie；HTTPS 由 Nginx/Kuboard 终止时仍要把 `X-Forwarded-Proto=https` 可靠传给服务；重启生效 |

这些变量放在部署使用的 `.env`、Compose 环境配置，或 K8s ConfigMap/Secret 中；不要在 Portal 的普通运行配置里寻找可编辑入口。除上述四项外，镜像模式本身仍须已经满足 `ANALYTICS_MODE=mirror`、只读 Source 和 `ANALYTICS_MIRROR_ACK=isolated-readonly` 等启动前提。

重启前先确认没有正在执行或待人工核验的维护任务。重启会让未完成任务变成 `interrupted`，并继续保留维护锁和同步暂停状态；任务核验完成前不要删除审计文件，也不要把 Origin 临时改成另一个地址。普通 PG 健康诊断只复用当前只读 Source，不需要这四个变量、维护账号或写权限。

生成一次专用主密钥（不要把输出提交到 Git）：

```bash
openssl rand -base64 32
```

将输出通过部署 Secret / 本地 .env 注入 ANALYTICS_CONFIG_MASTER_KEY。运行配置及历史使用 AES-256-GCM 随机 nonce 完整加密、文件权限 0600。没有主密钥时仍可保存非密钥配置，凭据仅从部署环境读取，不能在线保存。配置中心绝不回显密码、PG DSN、Redis URL、COS AKSK/SessionToken、SKey 或主密钥；更换凭据时需输入新值。已有加密文件必须保留原主密钥，丢失密钥无法读取历史。不要把主密钥和加密文件放在同一公开位置。

配置目录与仓库归档分离，独立备份配置文件和主密钥。恢复旧仓库不恢复历史 settings.json、currency.json、sync-runs.json；保持本机配置和启动选项。旧版本软件不会识别新配置中心，软件版本降级前应审查旧配置文件，不能把数据快照回退等同于配置回退。

## 在线生效策略

| 分类 | 生效方式 |
| --- | --- |
| 同步间隔、近期修正、应用 I/O、管理端 DuckDB 预算 | 无写任务/断点且引擎安全空闲后热更新 |
| 预热开关/天数、历史/滚动/个人排行 TTL、汇率与额度换算 | 同一安全提交后热更新；已存在 Redis Key 原 TTL 不强制改写 |
| PG 同源凭据轮换、Redis URL/namespace、COS/S3、历史回扫、日志文本、追平默认批次/速率、对客资源和并发/超时、管理员密码、SKey | 校验后持久化，明确待重启；不假装热生效 |
| 初始历史天数 | 重启后仅未初始化的数据仓库使用 |
| 容器硬 CPU/内存、挂载路径、监听、安全模式及兼容验收确认 | 部署管理，不开放在线修改 |

如果一个提交同时包含热更新和重启项，整组保存为待重启配置，旧进程继续使用原版本；重启后一起生效。PG 凭据变更必须暂停普通同步且来源 identity 不变，先做只读连接/表权限检查；跨数据库地址或逻辑源变化必须走现有受控来源绑定，不允许直接写入旧仓库。Redis 变更检查 PING，不迁移缓存；COS 检查 ListBucket（不是 PutObject 权限验收）。在线 S3 凭据更换要求 HTTPS。鉴权及 API 地址检查格式与预算，不自动向新地址发送用户凭据做测试。默认不自动开启对客兼容或脱敏日志兼容，仍需部署层明确 ACK 和真实验收。

每次提交校验预期版本、字段类型/范围、当前资源上限及配置依赖；管理员需明确确认；热更新时独占现有计算槽、检查写任务，持久化成功后才更新内存。保留12个历史版本，回退生成新版本而非覆盖历史。修改凭据后重启服务，旧会话失效。禁止授予 Portal Docker/K8s 管理权限。

## 对客 API：单源配置

「对客 API」只有一套设置，个人排行和 Request ID 日志共用同一个 New API 鉴权 Origin、已核实的日志保留起点和最大数据延迟。环境变量为 `ANALYTICS_CUSTOMER_API_ENABLED`（留空沿用旧开关、`0` 关闭、`1` 启用）、`ANALYTICS_CUSTOMER_API_AUTH_ORIGIN`、`ANALYTICS_CUSTOMER_API_SOURCE_FROM`（`YYYY-MM-DD`）、`ANALYTICS_CUSTOMER_API_MAX_LAG_SECONDS`（默认 300 秒）。统一启用前仍须完成两项独立的部署验收，见 [对客 API](customer-api.md)。保存后需要重启，菜单反映运行状态而非待生效值。共享保留起点按日期解析：个人排行使用 `ANALYTICS_SELF_RANKING_TIMEZONE`（默认 Asia/Shanghai），Request ID 日志固定按北京时间；修改该时区后，两个接口的起点时刻不再相同。

升级时，未配置统一开关则沿用旧部署及配置历史，只开放原来已启用的接口，不自动扩大开放范围；此时设置显示「沿用旧部署配置」，不会误标为两个接口均已启用。迁移时核对两套旧来源配置确实指向同一实例，填写新的共享参数并显式启用；显式关闭会关闭两个接口，即使旧开关仍是 `1`。对旧开关或同名来源字段设过部署锁的环境，迁移时也要核对 `ANALYTICS_CONFIG_LOCKED`；在线配置不能覆盖这些锁。锁定旧字段会同时锁定对应的共享字段，而统一启用后两个接口都读取共享字段，因此迁移时要把锁和取值一起改到 `ANALYTICS_CUSTOMER_API_*`。

仍在沿用、留有旧版本 Portal 值或待生效的旧字段，会在「对客 API」中以「旧版」只读行显示当前值和来源。Portal 旧值可在该行清除；来自部署配置的旧值需要在部署清单中删除。统一开关变化时，预览会按接口列出实际启用状态、鉴权地址、起点和最大延迟，把统一开关恢复为未配置前，请确认是否有旧版值会重新生效。

## 接口

仅正式管理员会话可访问（嵌入式只读会话不可访问）：

- GET /api/analytics/v1/admin/config：脱敏字段、保存版本、实际运行版本、待重启状态、历史版本号。
- POST /api/analytics/v1/admin/config/preview：expected_version、changes（字符串值，null 删除覆盖）或 restore_version。旧版对客字段只接受 null，写入新值返回 `CONFIG_FIELD_LEGACY_READONLY`。
- POST /api/analytics/v1/admin/config/test：相同草稿及 test_group。
- PUT /api/analytics/v1/admin/config：相同草稿及 confirm=true。

旧 /admin/settings 与 /admin/currency 接口兼容并进入同一持久化链路，存在待重启版本时拒绝覆盖。普通配置保存不触发进程重启。K8s/Compose 重启只影响 analytics-site。

## 离线恢复

如果保存了错误的重启参数导致无法启动，停止分析站后，用同一配置卷及原加密主密钥运行：

```bash
analytics-site config list
analytics-site config rollback --revision 1 --ack=offline-config-rollback
```

版本号从 list 获取，输出不含明文密钥；命令遵守部署锁定项。然后启动服务。若加密文件损坏或原密钥丢失，必须从独立配置备份恢复（不要删除数据库/数据仓库）。离线 backup/bootstrap/check 命令读取已保存配置覆盖；如有待重启变更，须先停止服务并确认期望使用的版本，不能把它们当作运行中配置查询。

## 验收

在隔离测试机验证：首次旧配置迁移、无密钥模式、设置主密钥并更换凭据、重启前后版本、并发写入冲突、热更新时后台任务保护、锁定配置、备份/恢复后配置不变、错误 PG/Redis/COS 连接拒绝、加密文件篡改及错误主密钥失败、离线回退。实际外部连接、前端和完整构建需镜像机执行。

Portal 恢复来源校验使用当前有效 DuckDB 预算，持有两个计算通道门禁；不会重新读取旧部署环境中的预算。新配置入口不会自动修改运行中的容器端口、挂载、物理资源或兼容接口安全确认。

## 操作界面分层

默认只显示常用项，可切换高级参数；草稿及待生效项始终显示，部署环境分类完整展示锁定项，不提供不可用的输入框。待重启提示列出对应字段，可直接定位。热更新、重启分析站、首次初始化、部署修改后重建容器四种生效方式明确区分，未新增环境变量或改变后端配置授权。PG 维护执行页列出当前 Origin、服务端安全状态与未满足条件；已有授权仍需核验目标及独立临时凭据。