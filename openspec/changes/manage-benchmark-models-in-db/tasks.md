## 1. 前置与安全确认

- [ ] 1.1 取得对铁律8 破例(每模型 relay SK 加密入库)的专项批准记录(用户/团队),在 PR 描述与 design 中留痕
- [ ] 1.2 评估将 `stationstore/crypto.go` 的 `skCipher` 提取为可跨 feature 复用内部包(如 `internal/shell/crypto`)的成本;定落点与命名,确保提取后 stationstore 行为不变
- [ ] 1.3 确认 benchmark 的 `Deps.LocalDB` 命名空间与既有 `bench_runs`/`bench_requests` 一致,`Feature.Migrations()` 可追加 `bench_models` DDL

## 2. 加密工具复用

- [ ] 2.1 提取/暴露共用 AES-256-GCM cipher(seal/open + newCipher,OPS_SECRET_KEY→SHA-256→32B),供 stationstore 与 benchmark 复用;不在 benchmark 内重复实现加密
- [ ] 2.2 迁移 stationstore 依赖到共用包并跑其既有测试,确认无回归
- [ ] 2.3 为共用 cipher 补/保留单测:seal→open 往返、密文篡改/错误 nonce 认证失败、密钥<32B 报错

## 3. 模型存储层(store)

- [ ] 3.1 在 benchmark store 追加 `bench_models` 建表 DDL(name UNIQUE、加密 SK 列 sk_ciphertext/sk_nonce 非空、categories JSON、created/updated_at),接入 `Feature.Migrations()`
- [ ] 3.2 实现模型 CRUD 存储方法:ListModels(不含 SK)、GetModelDecryptedSK(内部用)、InsertModel、UpdateModel、DeleteModel;categories []string↔JSON 互转
- [ ] 3.3 SK 写入走 cipher.seal;读取列表/详情不返回密文/明文,仅 has_sk;执行路径单独提供解密取 SK 的内部方法
- [ ] 3.4 store 层表驱动测试:CRUD、重名冲突、SK 加密往返、OPS_SECRET_KEY 缺失降级、categories 序列化

## 4. runner 从 db 加载 + 种子迁移

- [ ] 4.1 `newRunner` 装配改为:确保 bench_models 表存在 → 空表则读 embed yaml(合并 defaults)幂等种子导入(种子 SK 用 OPS_BENCH_SK 加密)→ 从 db 读模型构建 cfg.Models 与 clients
- [ ] 4.2 runner 加锁保护 cfg.Models/clients 并发读写;提供"重载单模型/全部模型"方法供 CRUD 后同步
- [ ] 4.3 CRUD 变更联动 runner:新增→建 client;更新→改配置并按运行态 Stop→Start;删除→先 Stop 再移除 client 与 cfg 条目
- [ ] 4.4 OPS_SECRET_KEY 缺失时 runner 降级:模型 SK 无法解密则该模型不可压测,ready/错误信息透出到 /api/config

## 5. CRUD API + 路由

- [ ] 5.1 handler 新增模型 CRUD:GET 列表(无 SK)、POST 新增(校验+加密)、PATCH/PUT 更新(留空不改 SK)、DELETE 删除;OPS_SECRET_KEY 不可用返回 503
- [ ] 5.2 feature.go 注册模型 CRUD 路由(Go 1.22 路径参数,注意 muxRouter 前缀)
- [ ] 5.3 与 restyle 的调档衔接:将「单模型调档 PATCH workers/qps」并入模型 update 路径,改为写库后按运行态重启(需 restyle 先合)
- [ ] 5.4 handler 层测试:列表不含 SK、新增校验/重名/缺 SK、更新留空保留 SK、删除停 group、503 降级

## 6. 管理界面(前端)

- [ ] 6.1 benchmark 功能页新增「模型通道管理」区/页(与 restyle-benchmark-embed 的 UI 重构协调,复用平台外壳与设计系统)
- [ ] 6.2 模型列表展示参数字段 + "已配置 SK"标志(不显示 SK);新增/编辑表单模态(遵铁律12 禁点遮罩关闭)
- [ ] 6.3 新增/编辑走 OpsUI 交互;SK 输入框编辑时留空表示不改;删除走 OpsUI.confirm(danger:true)
- [ ] 6.4 OPS_SECRET_KEY 不可用时界面提示不可管理(对齐 503 降级)

## 7. 验证

- [ ] 7.1 本地起 ops-site(dev),配置 OPS_SECRET_KEY + OPS_BENCH_SK,首次启动确认 yaml 种子导入 db、模型可见
- [ ] 7.2 实测 CRUD:新增/编辑/删除模型,确认参数生效、SK 不回显、运行中改删触发重启/停止
- [ ] 7.3 安全核验:直接查库确认 SK 为密文非明文;抓接口响应确认无 SK 明文/密文;日志无 SK 泄露
- [ ] 7.4 降级核验:去掉 OPS_SECRET_KEY 启动,确认模型写入/解密降级为 503、不落明文
- [ ] 7.5 迁移核验:db 非空重启不重复导入;跑全部 Go 测试(含 stationstore 回归)绿
