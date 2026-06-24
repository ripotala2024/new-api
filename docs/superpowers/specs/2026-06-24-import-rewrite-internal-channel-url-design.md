# 设计：导入时订正内网渠道地址

日期：2026-06-24
范围：`.claude/skills/new-api-config-migrate`（渠道导入流程）
类型：维护性变更（Tier 1，单文件改动）

## 背景与问题

渠道导出（`export-channels.sh`）用 `row_to_json` 整行序列化 `channels` 表，
其中 `base_url` 字段（new-api `channels.base_url`，可空）随整行进入 bundle JSON。

部分内部 CCH 相关渠道的 `base_url` 指向内网地址 `http://172.16.0.5:23000`。
把这份 bundle 导入到另一环境时，这些内网地址不可达，需要订正成目标环境
可访问的地址。当前导入流程没有任何 URL 订正逻辑，会原样灌入。

## 目标

导入渠道时自动检测 `base_url` 命中内网主机端口 `172.16.0.5:23000` 的渠道，
逐个列出（序号 / id / name / 当前 base_url），让用户输入一个统一的新
`host:port` 进行替换；不想改可直接回车跳过。

## 决策（已与用户确认）

1. 替换模型：统一替换——所有命中渠道替换为同一个新地址。
2. 匹配规则：`base_url` 文本包含子串 `172.16.0.5:23000` 即命中
   （不计 http/https 前缀与路径后缀）。
3. 输入语义：用户输入新的 `host:port`（如 `10.0.0.8:23000`）。脚本只把命中
   url 里的 `172.16.0.5:23000` 子串替换为该输入，保留原 scheme 与 path。
   若用户误带 `http(s)://` 前缀或尾随 `/`，剥离后再替换。
4. `--yes` 非交互模式：新增 `--rewrite-url <host:port>` 参数。若加了 `--yes`
   且命中了内网渠道但未传 `--rewrite-url`，报错停下，提示显式指定，
   避免静默把内网地址灌进目标库。

## 插入位置

`import-channels.sh`，在 plan 预览之后、暂存 channels.json 之后、生成 apply.sql
之前，对暂存的 `channels.json` 做一次 jq 变换。

放这里的理由：单独跑 `import-channels.sh` 与经 `import-all.sh` 编排都自动生效，
只改一处。`import-all.sh` 无需改动（它只透传 `--container/--db/--user/--yes`，
新增的 `--rewrite-url` 由用户在调用 `import-all.sh` 时一并透传，见下）。

注意：`import-all.sh` 当前 case 分支不识别 `--rewrite-url`，会落入
`-*) echo "未知参数"` 报错。因此 `import-all.sh` 需增加 `--rewrite-url <v>`
解析并存入变量，仅在调用 `import-channels.sh` 时追加该参数，不传给 pricing
导入器（pricing 导入器不接受未知参数，故必须定向转发，不能无脑透传给所有
section）。

## 流程（import-channels.sh）

```
... plan 预览 ...
1) jq 扫描 channels.json：命中数 hit_n、命中列表
2) 若 hit_n == 0：跳过订正，继续原流程
3) 若 hit_n > 0：
   - 列出命中渠道：序号 | id | name | 当前 base_url
   - 确定新地址 new_hp：
       a. 若传了 --rewrite-url：用它（剥离 scheme/尾斜杠）
       b. 否则交互模式：提示输入（回车=跳过订正）
       c. 否则（--yes 且未传）：报错退出
   - 若 new_hp 非空：
       jq 对命中渠道的 base_url 做子串替换 172.16.0.5:23000 -> new_hp
       回显"将订正 N 个渠道：id/name 旧->新"
4) 用（可能已订正的）channels.json 继续生成 apply.sql
```

## 数据流与字段

- 命中判定：`(.base_url // "") | contains("172.16.0.5:23000")`
- 替换：`.base_url |= gsub("172.16.0.5:23000"; $new_hp)`（jq gsub，$new_hp 为
  纯文本，含点号需注意 gsub 按正则解释——点号会匹配任意字符。为安全应转义为
  字面量匹配，或改用 `sub`/字符串 split-join。详见错误处理）。

## 错误处理与边界

- `OLD_HOST="172.16.0.5:23000"` 提为脚本顶部常量。
- jq `gsub` 第一参数是正则，`172.16.0.5:23000` 里的 `.` 会被当通配符。
  虽然命中同一字符串概率极高，仍应转义：用 `split(OLD)|join(NEW)` 字符串
  级替换（非正则），彻底规避。
- 用户输入剥离：去掉前导 `http://` `https://`、去掉尾随 `/`。
- 空输入（交互模式回车）：视为跳过订正。
- `base_url` 为 null 的渠道：`// ""` 兜底，不命中。
- 备份不受影响：自动备份发生在订正之前，备份的是目标库现状（与导入内容无关），
  回滚语义不变。

## 测试

1. 构造含命中渠道（http://172.16.0.5:23000 + 带 path 的变体）与非命中渠道的
   channels.json，验证：
   - 命中计数正确；非命中不动。
   - 只换 host:port，保留 scheme 与 path（如
     `http://172.16.0.5:23000/v1` -> `http://10.0.0.8:23000/v1`）。
   - 输入带 `https://`/尾斜杠时被正确剥离。
   - 含点号的 host:port 字面替换，不发生正则误匹配。
2. `--yes` + 命中 + 无 `--rewrite-url`：报错退出，库未改动。
3. `--yes` + `--rewrite-url`：直接替换，无交互。
4. 交互回车跳过：原样导入。
5. 跨库回归：导出 -> 新临时库导入并订正 -> 校验 base_url 已改、其余字段一致。

## 不做（YAGNI）

- 不做逐渠道填不同地址（用户已选统一替换）。
- 不做旧地址可配置（固定 172.16.0.5:23000，需要改时改常量即可）。
- 不改导出端（订正只在导入侧）。
