# repro — 断流计费排查脚本

流式断流场景下上游计费行为的复现与探测脚本。背景与结论见 `../docs/断流计费排查简报.md`。

## 快速开始（推荐用统一入口 probe.sh）

```bash
cd repro
./probe.sh init              # 首次：从模板生成 probe_config.json
# 编辑 probe_config.json 填入各渠道 key
./probe.sh list              # 列出可用渠道
./probe.sh probe dm-fox      # 断流探测（默认 abort）
./probe.sh probe packy normal   # 跑完整流，看上游真实 usage
./probe.sh frames packy      # 带 h2 帧调试，确认是否发出 RST_STREAM
./probe.sh local sk-xxx      # 直连本地 new-api(:3000) 端到端硬断流
```

## 配置

密钥不写进脚本，统一放在 `probe_config.json`（已被 `.gitignore` 忽略，不入库）。
新增渠道：直接在 `probe_config.json` 的 `channels` 里加一项 `{ url, key, model }` 即可，无需改代码。

## 脚本说明

- `upstream_direct_probe/main.go` — 直连指定上游发流式请求，验证上游是否响应 HTTP/2 `RST_STREAM CANCEL`。
  ```bash
  cd upstream_direct_probe
  go run main.go <渠道名>          # 默认 abort：收到 N 个 chunk 后主动断流
  go run main.go <渠道名> normal   # 跑完整流，打印上游末尾真实 usage
  # 观察 h2 帧（确认 RST_STREAM 发出）：
  GODEBUG=http2debug=2 go run main.go <渠道名> 2>frames.log
  ```
  判定：断流后到上游后台核对计费——只计少量 token 说明上游响应取消；仍计满则上游不响应（网关侧无法规避）。

- `abort_test.py` — 直连本地 new-api（127.0.0.1:3000）发流式请求并硬断开（SO_LINGER=0 发 RST），复现端到端断流。令牌从命令行参数或 `NEWAPI_TOKEN` 环境变量读取：
  ```bash
  python3 abort_test.py <new-api-token>
  ```

- `disconnect_client.py` / `mock_upstream.py` — 早期客户端断开 / 模拟上游脚本。

- `stream_cancel_repro.py` — 断流取消复现脚本。
