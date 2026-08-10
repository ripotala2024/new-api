---
name: diagnose-billing-drift
description: Diagnose and reproduce billing discrepancies in New API where this station's charged tokens differ from the upstream's real usage — the "usage 末帧丢失 → 本地估算兜底 → 计费虚高" class of bugs. Use whenever the user reports 计费不对 / 扣费虚高 / 多扣了 / 成本对不上 / 上游输入和我们不一致 / 输入token对不上 / 本地计费 / local_count_tokens / 断流计费 / client_gone / 流异常 / 缓存token丢了 / 上游80万我们200万, or asks why a request was charged more than the upstream reported. Provides a triage question list, a decision tree over stream EndReason and usage source, SQL to pull the drifting logs out of PostgreSQL, and a one-command Docker reproduction stack (dual new-api + fault-injection proxy) that turns this intermittent production bug into a 100% deterministic repro.
---

# 诊断计费漂移(本站扣费 vs 上游真实 usage 不一致)

排查「本站按 X token 扣费,上游实际只有 Y token」这一类问题。根因几乎总是同一个:
**上游把真实 usage 放在流的最后一帧,末帧一旦没到本站,本站就回退用本地 tokenizer 估算去计费。**

本技能提供三样东西:
1. **问诊清单** — 用户怎么描述,你先问什么(见 §1)
2. **判定决策树** — 从日志字段直接定性(见 §2、§3)
3. **可复现环境** — `repro/billing_drift/` 下的一键 Docker 栈,把偶发变成 100% 必现(见 §5)

背景与完整结论:`docs/断流计费虚高复现与修复方案.md`
所有路径相对仓库根 `/d/new-api`。

---

## 1. 问诊:用户会怎么说,你先问什么

用户的典型说法(命中任一即进入本流程):

- 「上游输入 80 万,我们平台按 200 万计价,成本多算了」
- 「扣费虚高 / 多扣了 / 客户投诉账单不对」
- 「计费模式显示**本地计费**,不是上游返回」
- 「流状态是异常 client_gone / context canceled」
- 「缓存 token 没算进去 / 缓存读丢了」

**先要三样东西,不要凭空推理:**

| 要什么 | 为什么 | 从哪拿 |
|--------|--------|--------|
| 出问题那条日志的 **Request ID** 和 **上游请求 ID** | 唯一能把本站和上游对上的钥匙 | 用量日志详情弹窗 |
| 那条的 **流状态** 和 **计费模式** | 直接定性走没走兜底 | 同上 |
| 上游站那条的 **真实 usage** | 确认落差方向与幅度 | 拿上游请求 ID 去上游站查 |

关键关联规则(已实测验证):

```
本站日志的 upstream_request_id  ==  上游日志的 request_id
```

拿本站的 `upstream_request_id` 去上游站按 `request_id` 搜,就能找到同一次请求的上游视角。

**必须问清的一个配置**:上游站(以及链路上每一层)的
「客户端断开时同步断开上游」开关(`UpstreamBindClientContext`,默认关)开没开。
它决定上游还有没有真实值可查 —— 见 §3。

---

## 2. 一眼定性:两个字段决定一切

打开那条日志详情,只看两个字段:

| 计费模式 | 流状态 | 结论 |
|----------|--------|------|
| **上游返回** | 正常 (eof/done) | 正常,用的是上游真实 usage。不是本类问题 |
| **本地计费** | 异常 (client_gone / timeout / scanner_error / eof) | **命中本类 BUG**:末帧丢失 → 本地估算 → 计费错误 |

数据库层面的判定钥匙(`logs.other` 里的 JSON):

- `"local_count_tokens":true` → 这条走了**本地估算**,计费不可信
- `"stream_status":{"status":"error","end_reason":"..."}` → 流异常结束及原因

---

## 3. 决策树:是不是本类问题,以及能不能救

```
那条日志「计费模式」是「本地计费」吗?
├─ 不是(上游返回) → 不是本类问题,另找原因(倍率配错/模型映射/分组倍率)
└─ 是
   └─ 上游返回过 200 吗?(看上游站有没有这次的记录)
      ├─ 没有 → 本站通常不扣费; 若扣了是另一个 BUG
      └─ 有 → 命中本类 BUG。再看上游那条记录是否完整:
         ├─ 上游有完整真实 usage(如 80 万)
         │   → 【可救】上游算完了,只是本站没读到末帧
         │   → 修复方向: 结算前同步延迟回查上游真实 usage
         └─ 上游也是残缺/canceled(上游被级联掐断)
             → 【难救】需确认「客户端断开时同步断开上游」开关是否开着
             → 开着才会级联 cancel; 关着(默认)上游会跑完, 属上一种
```

**为什么开关关着上游仍有真实值**(最容易搞混的点):

连接和流是两件事。
- **连接**(下游发给上游的 HTTP 请求):开关控制它会不会被 cancel。关 → 用独立
  `context.Background()`,客户端断开不影响,**上游继续跑完并落库真实值**。
- **流**(读上游响应体的循环):`relay/helper/stream_scanner.go` 里写死监听
  `c.Request.Context().Done()`,**客户端一断就立即 return 停止读**,不受开关控制。

结果:上游把 usage 末帧发出来了,但本站已经不读了 → 拿不到 → 用本地估算。

---

## 4. 从库里捞出所有受影响的请求

```bash
# 找容器(项目约定: PG 跑在本机 docker)
docker ps --format '{{.Names}}\t{{.Image}}' | grep -i postgres

# 统计: 走了本地估算的消费日志有多少, 按流结束原因分布
docker exec <pg容器> psql -U <user> -d <db> -c "
SELECT
  substring(other from '\"end_reason\":\"([a-z_]+)\"') AS end_reason,
  count(*)                                            AS cnt,
  sum(quota)                                          AS total_quota,
  sum(prompt_tokens)                                  AS total_prompt_tokens
FROM logs
WHERE type = 2
  AND other LIKE '%\"local_count_tokens\":true%'
  AND created_at > extract(epoch from now() - interval '7 days')::bigint
GROUP BY 1 ORDER BY cnt DESC;"

# 捞明细(拿 upstream_request_id 去上游站逐条核对真实值)
docker exec <pg容器> psql -U <user> -d <db> -c "
SELECT id, to_timestamp(created_at) AS t, username, model_name,
       prompt_tokens, completion_tokens, quota,
       request_id, upstream_request_id
FROM logs
WHERE type = 2
  AND other LIKE '%\"local_count_tokens\":true%'
ORDER BY quota DESC LIMIT 20;"
```

跨库注意:`common.UsingLogDatabase` 可能把日志分到独立库/ClickHouse,
上面 `LIKE` 写法在 SQLite/MySQL/PG/ClickHouse 都可用(见 `model/log.go` 的
`streamErrorOtherPattern` 注释)。

---

## 5. 复现环境(把偶发变必现)

生产里末帧丢失靠网络运气,不可控。本栈用一个**故障注入代理**让它 100% 必现。

### 拓扑

```
[压测脚本]
   ↓ 下游令牌
[下游 new-api :13000]          ← 客户视角, 复现虚高
   ↓ 渠道 base_url = http://repro-cut:13003
[repro-cut 故障注入代理 :13003] ← 在 usage 末帧前掐断「下游这一跳」
   ↓ 转发, 同时自己把上游流读完(不影响上游)
[上游 new-api :13002]          ← 持有真实 usage, 正常落库
   ↓ 渠道 base_url = http://repro-mock:18080
[repro-mock 假上游 :18080]      ← 完整返回 usage, 真实 prompt_tokens=800000

共用 repro-pg: 下游库 new-api-downstream / 上游库 new-api-upstream
```

**repro-cut 是什么**:不是业务渠道,是个**故障注入代理**。它把上游 SSE 一帧帧回吐给下游,
但识别到 `finish_reason` 后、usage 末帧到达前**主动硬断**(`SO_LINGER=0`)与下游的连接;
切断后仍在后台把上游流读完,所以上游完整落库真实值。
一句话:用代码把「网络在末帧前抖了一下」变成确定行为。

### 启动(两条命令)

```bash
# 1. 起栈(首次会构建镜像; 用完整 Dockerfile.repro, 带前端 UI)
docker compose -p repro -f repro/billing_drift/docker-compose.repro.yml up -d --build

# 2. 一键初始化(幂等, 可重复跑): 建 root + 渠道 + ability + 令牌 + 重启加载路由
bash repro/billing_drift/bootstrap.sh
```

输出:

```
下游 UI : http://localhost:13000  (root / 12345678)
上游 UI : http://localhost:13002
下游令牌: sk-downstreamtok00000000000000000000
上游令牌: sk-upstreamtok0000000000000000000000
```

### 驱动(两种复现路径,都已验证)

```bash
# A. 客户端主动断开(最贴近生产 client_gone)
python repro/billing_drift/client_disconnect_test.py
```

实测输出(下游 vs 上游,同一次请求):

```
[+] 下游日志(虚高估算):
    15|15|1125|{"admin_info":{"local_count_tokens":true,...
[+] 上游日志(真实80万):
    800000|5|30000188|{"admin_info":{"use_channel":["1"]},...
```

```bash
# B. cut 代理断流 + 测量上游落库延迟(决定同步/异步方案的关键数据)
python repro/billing_drift/probe_timing.py 3
```

实测输出:

```
[1] delta=+273ms  轮询耗时=148ms  上游晚落库(需异步)
[2] delta=+255ms  轮询耗时=127ms  上游晚落库(需异步)
[3] delta=+254ms  轮询耗时=113ms  上游晚落库(需异步)
```

`delta` = 上游真实日志落库时刻 − 下游结算时刻。**恒为正 ~250-320ms**:
下游结算那一刻上游还没落库,所以**结算时立即同步回查一定查空**,
必须「同步等 1~2 秒再查」或异步。这是方案选型的硬数据。

### 关掉

```bash
docker compose -p repro -f repro/billing_drift/docker-compose.repro.yml down -v
```

---

## 6. Gotchas(实战踩的,不是推测)

- **直插 channels/abilities 后必须重启两站**,否则分发层不认新渠道,报
  `503 No available channel for model`。`bootstrap.sh` 第 4 步已内置重启。
  (即使 `MEMORY_CACHE_ENABLED` 没开也要重启。)
- **下游渠道的 `key` 必须填上游站的有效令牌**,否则上游返回 401。`bootstrap.sh` 已处理。
- **`Dockerfile.dev` 跳过前端构建**,首页只返回占位文字 `use frontend dev server`,
  没有可点的 UI。要 UI 必须用 `repro/billing_drift/Dockerfile.repro`。
- **`--log-dir /app/logs` 会让容器重启循环**(镜像里没这目录)。复现栈已去掉该参数。
- **`context canceled` 不代表上游被掐断**。它是
  `stream_scanner.go:229` 记的 `c.Request.Context().Err()`,指**客户端到本站**那一跳断了。
  别据此判断上游连接状态,要去看开关配置。
- **本地估算永远还原不出缓存拆分**。上游真实 usage 会拆
  输入 / 缓存读(约满价 1/10)/ 缓存创建;本地估算只能给一个总数,
  于是把便宜的缓存读按满价算 → 命中缓存的请求几乎必然被高估。
- **docker.io 直连可能超时**。本环境用 `docker.m.daocloud.io` 拉基础镜像后
  `docker tag` 回官方名,再构建。
- **别用 `curl` 探测**(会被 hook 拦成 context-mode)。用
  `docker exec <容器> wget -qO-` 或宿主 `python urllib`。

---

## 7. 修复方向(结论,非本技能执行范围)

按 §5 实测的 ~250-320ms 落库延迟,方案是**结算前同步延迟回查**,三级取值:

1. 流内真实 usage(`PromptTokens > 0`)→ 直接用,不回查,零开销
2. `PromptTokens == 0` 且有 `upstream_request_id` → 同步等 1~2s,按 id 回查上游真实 usage
3. 回查失败 → 才回落本地估算,保留 `local_count_tokens=true` 标记

关键:结算发生在响应之后(`relay/compatible_handler.go:207-221`,
`DoResponse` → `PostTextConsumeQuota`),所以**结算前补上真实值就是一次扣对**,
不需要事后冲正退款。详见 `docs/断流计费虚高复现与修复方案.md` §6。
