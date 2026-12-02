# Browser Tools（优先使用宿主现有能力）

优先复用 Octop Browser 官方 Skill，或已批准的其他 browser 工具。官方 CLI 以命名 profile 复用登录态；MCP 或 Python SDK 是可选，不开发新 MCP。具体命令以宿主版本 --help 为准。

- 在可信调度侧将账户映射到专用 profile，预先限定网络出口和允许的 origin；模型不能选择任意 profile 或任意 CDP 地址。
- 先确认浏览器当前账户、origin 和页面状态，再读数据；如果重定向出范围，停止，不跟随。禁止切换其他人的标签页。
- Octop Browser：可使用 navigate（允许 origin 内已知 URL）、dom-tree（minimal/interactive/full/structured 按需）、wait、screenshot（只截必要区域且脱敏）、reload（确认不会重复提交）、scroll、click（仅明确只读菜单、日期选择器；每次先刷新 dom-tree 引用）。不使用 type/fill/press 提交业务表单，不运行任意 eval-js，不读取 storage、Cookie 或请求头，不执行下载或脚本。
- 自动化工具实际权限控制由宿主实现；此文档不能代替沙箱。通用 shell、任意 JS、跨域导航或能够访问凭据的工具不可暴露给模型；如果宿主无法约束，就只允许可信操作者运行 PoC，禁止无人值守。
- 需要人登录、验证码、MFA 或站点风控时立即返回 human_required；人工验证后由调度器重新发起新任务。不要尝试自动破解、反复提交或绕过访问控制。
- 证据使用宿主生成的脱敏引用、原始金额文本、字段语义及时间；不要截取或回传整页账号敏感信息。未经独立证据不得晋升成功。

## 固定脚本执行
scripts/browser_query.py 由可信调度器调用 Octop CLI `eval-js --profile ... --json`，读取 `scripts/browser/manifest.json` 中批准的固定 JS。要求已预先打开准确余额页；刷新前后验证 origin/path/fragment 且拒绝非空查询参数；运行前还会核对固定脚本中的跨域后端 origin（如 Cloubic、Krill、BigModel）。运营须显式加入允许列表并落实出口控制；同一 profile 必须串行调度。只返回数值与受限错误码，不返回 raw 数据。这里的固定 eval 属于受信任执行器，不向模型开放任意 eval。候选观察值不自动确认；显式 0 可保留为候选收据，但不能充当确认余额。提供私有 evidence-dir 时保留脱敏候选数值及脚本 SHA256；Octop 实例的 JSON 返回形状与 Promise 执行需实测。
