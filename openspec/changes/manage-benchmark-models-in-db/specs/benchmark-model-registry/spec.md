## ADDED Requirements

### Requirement: 模型通道持久化到数据库

系统 SHALL 将 benchmark 模型通道持久化到 benchmark 命名空间的本地 SQLite(经 `Feature.Migrations()` 建表、`Deps.LocalDB` 取库,与 `bench_runs`/`bench_requests` 同库)。模型记录 MUST 包含参数字段(name 唯一、base_url、workers、qps、stream、prompt_target_tokens、max_tokens、temperature、categories)与加密 SK 列(密文 + nonce)。运行期模型来源 SHALL 为数据库,而非内嵌 yaml。

#### Scenario: 建表与命名空间

- **WHEN** benchmark feature 初始化
- **THEN** 系统 SHALL 在 benchmark 命名空间库中确保 `bench_models` 表存在,不与其他 feature 共库

#### Scenario: 运行期以 db 为模型来源

- **WHEN** runner 装配并加载模型通道
- **THEN** 系统 SHALL 从 `bench_models` 读取全部模型构建运行配置与客户端,不再在运行期以 yaml 为模型来源

### Requirement: 模型通道完整 CRUD

系统 SHALL 提供模型通道的增、删、改、查 API。新增 MUST 校验 name 非空且唯一、workers≥1、prompt_target_tokens≥1000、max_tokens≥100、categories 非空、base_url 非空、SK 非空。更新 SHALL 支持修改任意参数字段;删除 SHALL 按 name 或 id 移除模型。

#### Scenario: 新增模型

- **WHEN** 用户提交合法的新模型通道(含 SK)
- **THEN** 系统 SHALL 加密 SK 后持久化该模型,后续压测可使用该通道

#### Scenario: 新增重名模型

- **IF** 提交的模型 name 已存在
- **THEN** 系统 SHALL 拒绝并返回冲突错误,不覆盖既有模型

#### Scenario: 新增非法参数

- **IF** 提交的模型缺少 SK,或 workers<1 / prompt_target_tokens<1000 / max_tokens<100 / categories 为空 / base_url 为空
- **THEN** 系统 SHALL 拒绝并返回校验错误,不写入任何记录

#### Scenario: 更新模型参数

- **WHEN** 用户更新某模型的参数字段
- **THEN** 系统 SHALL 持久化新参数;若该模型正在压测,按运行态以新配置重启其 group

#### Scenario: 删除模型

- **WHEN** 用户删除某模型
- **THEN** 系统 SHALL 移除该记录;若该模型正在压测,先停止其 group 再删除

### Requirement: 每模型 SK 强制且加密存储

系统 SHALL 为每个模型通道强制配置独立 relay SK,并以加密形式存储,MUST NOT 明文入库。加密 SHALL 复用 ops-site 既有 AES-256-GCM 设施(`OPS_SECRET_KEY` 派生密钥、随机 nonce、GCM 认证),密文与 nonce 分列存储。系统 MUST NOT 提供"无 SK 回退共用 `OPS_BENCH_SK`"的运行期选项。

#### Scenario: SK 加密落库

- **WHEN** 新增或更新模型并提供 SK 明文
- **THEN** 系统 SHALL 用 AES-256-GCM 加密 SK,存储密文与随机 nonce,库中不存在 SK 明文

#### Scenario: OPS_SECRET_KEY 不可用

- **IF** `OPS_SECRET_KEY` 缺失或短于 32 字节
- **THEN** 涉及 SK 的写入与解密 SHALL 降级为不可用(返回服务不可用),系统 MUST NOT 以明文存储或使用 SK

#### Scenario: 更新时不改 SK

- **WHEN** 用户更新模型但未提供新 SK(留空)
- **THEN** 系统 SHALL 保留原加密 SK 不变,仅更新其余参数

### Requirement: SK 永不回显

系统 MUST NOT 在任何读取接口(列表、详情)中返回 SK 的明文或密文。读取响应 SHALL 仅以布尔标志表明该模型是否已配置 SK。SK 明文 SHALL 仅在压测执行时于后端内存解密使用,不写入日志、不回传前端。

#### Scenario: 列表不含 SK

- **WHEN** 前端请求模型通道列表或详情
- **THEN** 响应 SHALL 不包含 SK 明文或密文,仅含参数字段与"是否已配置 SK"标志

#### Scenario: 执行时内存解密

- **WHEN** runner 为某模型发起压测请求
- **THEN** 系统 SHALL 在后端内存解密该模型 SK 用于 relay 调用,SHALL NOT 将 SK 写入日志或响应

### Requirement: yaml 到 db 首次种子迁移

系统 SHALL 在模型表为空时,以内嵌 `assets/config.yaml` 作为首次种子导入数据库(defaults 合并展开进每条模型),导入 MUST 幂等(重复启动不产生重复模型)。表非空时 SHALL 忽略 yaml,以 db 为准。

#### Scenario: 首次启动空表种子导入

- **WHEN** benchmark 首次启动且 `bench_models` 为空
- **THEN** 系统 SHALL 将内嵌 yaml 的模型(合并 defaults)导入 db,种子模型的 SK 以 `OPS_BENCH_SK` 加密赋值

#### Scenario: 已有模型时不重复导入

- **IF** `bench_models` 已存在记录
- **THEN** 系统 SHALL 跳过 yaml 种子导入,运行期完全以 db 模型为准

#### Scenario: 种子导入幂等

- **WHEN** 种子导入执行(含并发或重复启动)
- **THEN** 系统 SHALL 借助 name 唯一约束保证不产生重复模型记录
