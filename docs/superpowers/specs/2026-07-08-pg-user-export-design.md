# PG 用户数据剔除导出/导入脚本设计

- 日期:2026-07-08
- 脚本路径:`scripts/pg-migrate-exclude-zy.sh`
- 状态:已确认设计,待评审

## 1. 目标

新增一个 bash 脚本,从 PostgreSQL 库中导出**排除指定用户(用户名 `sknie@baai.ac.cn`,id=39)相关数据**之后的其余数据,生成可导入的 SQL 并 gzip 压缩;同时支持把导出物导入到目标库。全程中文、向导式交互、所有模式支持 dry-run。

排除定义:id=39 用户账号本身,及其名下的令牌、日志、额度、订单等一切按 `user_id` 关联的业务数据,全部不进入导出;全局共享表(渠道、定价、配置等)全量保留。

## 2. 技术选型

纯 bash + `psql` 的 `COPY (SELECT ...)` / `INSERT` 语句,与现有 `scripts/*.sh`(`newapi-pg-backup.sh` 等)风格一致,无需编译。

原因:`pg_dump` 只能整表排除,无法做"排除某用户的行"这种行级过滤;`COPY (SELECT ... WHERE user_id!=39)` 才能精确控制行级。

依赖:`psql`、`gzip`。连接支持三种后端,向导中选择或环境变量指定:

1. **docker**(默认):`docker exec <容器> psql`,本机 compose 部署,容器名默认 `new-api-dev-pg`(可能因部署不同而变),环境变量 `PG_CONTAINER` 覆盖。
2. **k3s/kubectl**:`kubectl -n <ns> exec <pod> -- psql`,生产 k3s 部署,命名空间默认 `newapi-master`、pod 选择器 `app=postgres`(动态取 Running pod 名),环境变量 `NAMESPACE`/`POD_SELECTOR` 覆盖。
3. **原生 psql**:设置 `PG_HOST` 时走 `psql -h`,远程直连。

三后端共用 `PG_USER`(root)/`PG_DB`(new-api)。后端由 `PG_BACKEND` 环境变量(`docker`/`k3s`/`native`)或向导选择决定;未指定时向导询问。启动时检测依赖缺失即报错退出。`set -euo pipefail`。

## 3. 四种模式与产物配对

| 模式 | 动作 | 产物/消费 | logs 语句格式 |
|---|---|---|---|
| 1 提取所有数据 | 导出全部表(排除 id=39)+ 分组清单 | 产出全量包 `full_<ts>.sql.gz` | COPY(快、体积小) |
| 2 只提取日志数据 | 仅导出 logs(排除 id=39) | 产出日志包 `logs_<ts>.sql.gz` | INSERT ... ON CONFLICT(id) DO NOTHING |
| 3 导入所有数据 | 消费全量包 | 每表 TRUNCATE 重建 | COPY |
| 4 导入增量日志数据 | 消费日志包 | INSERT ... ON CONFLICT(id) DO NOTHING | INSERT |

关键取舍:logs 表在**全量包**中用 `COPY`(540 万行,速度与体积最优);在**日志包**中用 `INSERT ... ON CONFLICT(id) DO NOTHING`(支持增量去重)。两种包各配各的导入模式,不混用:

- 模式 1 全量包 → 只由模式 3 消费(TRUNCATE 重建)
- 模式 2 日志包 → 只由模式 4 消费(ON CONFLICT 增量)

产物为单个 `.sql.gz` 压缩包,内含所有相关表语句,按依赖顺序排列;全量包额外含 `__groups__` 分组清单(供导入时建占位渠道,见 §5.3)。导入时 `zcat pkg.sql.gz | psql` 一气执行。

## 4. 表分类(逐表确认,硬编码在脚本顶部)

排除逻辑不动态推断,表清单与过滤条件硬编码为脚本顶部数组,避免误判。

### 4.1 行级过滤表(`WHERE user_id != 39`,共 17 张)

`logs`、`tokens`、`quota_data`、`token_depts`、`login_logs`、`redemptions`、`two_fas`、`two_fa_backup_codes`、`checkins`、`midjourneys`、`passkey_credentials`、`tasks`、`top_ups`、`user_oauth_bindings`、`user_subscriptions`、`subscription_orders`、`subscription_pre_consume_records`

（探测当前库:logs 540万行/id39 406万、tokens 529/221、quota_data 40662/11562、token_depts 28/15 有实际数据,其余当前无 id39 数据但仍加 WHERE 保持逻辑一致。）

### 4.2 users 表(`WHERE id != 39`)

账号本身也排除,id=39 用户彻底不入导出。

### 4.3 全局表(全量保留,无 WHERE)

`options`、`models`、`authz_roles`、`casbin_rule`、`custom_oauth_providers`、`prefill_groups`、`sql_exec_logs`、`sql_templates`、`subscription_plans`、`system_instances`、`system_task_locks`、`system_tasks`、`perf_metrics`、`vendors`、`setups`

### 4.4 不导出表:channels、abilities

`channels`、`abilities` **不导出也不导入**。目标站需重建渠道,导出旧渠道无意义,且 `abilities.channel_id` 会指向不存在的旧渠道形成悬空,分组能力全废。

替代方案:导出时只从 `abilities.group` 抽取去重分组清单(排除 `default`、`VIP1`、`repro` 等非渠道业务分组),存入包中的 `__groups__` 清单;导入时按清单生成占位渠道(见 §5.3)。abilities 由系统在渠道保存时自动派生,占位渠道建好、后台改好并保存后会自动重建,无需导入。

（脚本运行时应校验:实际库表全集 = 4.1 + 4.2 + 4.3 + 4.4,发现未登记的新表则告警并中止,防止漏导。）

## 5. 导入行为

### 5.1 通用

- 导入期间设 `SET session_replication_role = replica`,禁用外键触发与约束检查,规避表间依赖顺序问题;导入完成复位为 `origin`。

### 5.2 各模式差异

- 模式 3 全量:每表 `TRUNCATE ... RESTART IDENTITY CASCADE` 后导入。**TRUNCATE 会清空目标库现有数据**,执行前必须二次确认(dry-run 除外),明确警告不自动备份。channels/abilities 不 TRUNCATE(不在包内,由 §5.3 建占位)。
- 模式 4 增量:仅对 logs 执行 `INSERT ... ON CONFLICT(id) DO NOTHING`,已存在行自动跳过,不清空。

### 5.3 占位渠道生成(模式 3 全量导入时)

导入全量包时,除恢复 §4.1/4.2/4.3 表数据外,额外按包中 `__groups__` 分组清单为每个分组建一条占位渠道:

- **name** = `<业务站前缀>-<分组原值>`,如 `灵妙业务站-1-Claude专属1-AWS直连`。业务站前缀在向导中询问(默认「灵妙业务站」)。分组名用库真实值,不做改写。
- **group** = 分组原值(单分组,不逗号拼接)。
- **占位初值(统一,便于后台改):** `type=1`(OpenAI 兼容)、`key='PLACEHOLDER'`、`models=''`、`base_url=''`、`status=2`(手动禁用,防误路由)、`priority=0`、`weight=0`。
- 用 `INSERT ... ON CONFLICT DO NOTHING`(按 name 或 group 判重),重复导入不产生重复占位渠道。
- 当前库经探测:排除 default/VIP1/repro 后共 **22 个分组**,即建 22 条占位渠道。

模式 4(仅增量日志)不涉及渠道,跳过本步。占位渠道建好后,你在后台补全 key/base_url/models 并保存,系统会自动重建对应 abilities。

## 6. 向导式交互

纯中文分步:

1. 选模式(1-4)
2. 选连接后端:docker(本机 compose,默认)/ k3s(生产,ns=newapi-master pod app=postgres)/ native(远程 psql -h);可环境变量预设
3. 导入模式(3/4)选择包文件路径,并校验包类型与模式匹配(全量包不能喂模式 4,反之亦然);模式 3 询问业务站前缀(默认「灵妙业务站」)
4. 展示即将执行的动作摘要(涉及表、过滤条件、预估行数、目标库、将建的占位渠道数)
5. 二次确认后执行

## 7. Dry-run

所有模式支持 `--dry-run`:

- 导出:打印每表将执行的 SQL 语句与预估行数(`SELECT count(*) WHERE ...`),不写文件。
- 导入:打印将执行的语句与影响行数;用事务 `BEGIN ... ROLLBACK` 探测实际影响但不落库。

## 8. 非目标(YAGNI)

- 不做定时调度(交给外部 crontab)
- 不做多用户/参数化排除(id=39 为本次明确目标,作为脚本顶部常量,便于日后改)
- 不做跨库类型(MySQL/SQLite),仅 PG
- 不自动备份目标库(靠二次确认与警告)
- 不导出 channels/abilities,不迁移旧渠道配置(占位渠道 key/base_url/models 由后台人工补全)
- 占位渠道 name 前缀之外不做多业务站批量适配(前缀单值,足够本次)
