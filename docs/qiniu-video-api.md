# 七牛视频（Veo 3.1）调用文档

本站通过七牛 AI 推理平台的 fal 队列协议提供 Google Veo 3.1 视频生成。

- 服务地址：`http://localhost:3000`
- 可用模型：`veo3.1`（标准档）、`veo3.1-fast`（快速档）

> 这两个短名对应七牛官方的 `veo-3.1-generate-001` 和
> `veo-3.1-fast-generate-001`。调用时请使用短名，官方长名未对外暴露。

---

## 1. 提交任务

```
POST /v1/video/generations
Authorization: Bearer <你的令牌>
Content-Type: application/json
```

最小请求：

```bash
curl -X POST http://localhost:3000/v1/video/generations \
  -H "Authorization: Bearer sk-xxxx" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "veo3.1-fast",
    "prompt": "a paper boat drifting on still water, static camera"
  }'
```

返回：

```json
{
  "request_id": "task_YA9S3hwAcpASvuZoYhYDbn1t9nEYeQG5",
  "task_id": "task_YA9S3hwAcpASvuZoYhYDbn1t9nEYeQG5"
}
```

视频生成是异步的，拿到 `task_id` 后轮询查询接口。

---

## 2. 参数说明

### 时长

只支持 **4 / 6 / 8 秒**三档。两种写法都可以：

```json
{ "duration": 4 }
```

```json
{ "metadata": { "duration": 4 } }
```

**非档位值会向上吸附，并按吸附后的秒数计费。** 传 5 秒实际出 6 秒的片、
按 6 秒收费（Fast 无声 720p、基准价 $0.08 时为 $0.48）。传 1~3
秒同样吸附到 4 秒。超过 8 秒按 8 秒处理。

不传时长时上游默认出 **8 秒**，计费也按 8 秒。想控制成本务必显式指定。

### 分辨率

两种写法，`metadata.resolution` 优先于顶层 `size`：

```json
{ "size": "1280x720" }
```

```json
{ "metadata": { "resolution": "4k" } }
```

计费区分 **720p / 1080p / 4K** 三档，并分别区分有声、无声：

| 写法 | 档位 |
|---|---|
| `720p`、`1280x720` | 720p |
| `1080p`、`1920x1080`、`1080x1920` | 1080p |
| `4k`、`2160`、`3840x2160`、长边 ≥ 3000 的尺寸 | 4K |

`metadata` 里用 `quality` 代替 `resolution` 也认。

### 声音

```json
{ "metadata": { "generate_audio": false } }
```

`generateAudio`、`audio` 这两个键名也认。

**不传这个参数默认按「有声」计费**，而有声比无声贵（标准档 2 倍、
快速档 720p 为 1.25 倍、1080p 为 1.2 倍、4K 为 1.2 倍）。只要不需要声音，就显式传 `false`。

---

## 3. 查询任务

```
GET /v1/video/generations/{task_id}
Authorization: Bearer <你的令牌>
```

```bash
curl -H "Authorization: Bearer sk-xxxx" \
  http://localhost:3000/v1/video/generations/task_YA9S3hwAcpASvuZoYhYDbn1t9nEYeQG5
```

成功时的关键字段：

```json
{
  "code": "success",
  "data": {
    "task_id": "task_YA9S3hwAcpASvuZoYhYDbn1t9nEYeQG5",
    "status": "SUCCESS",
    "progress": "100%",
    "quota": 400000,
    "result_url": "https://aitoken-video.qnaigc.com/.../1.mp4?e=...&token=...",
    "fail_reason": ""
  }
}
```

`status` 取值：`NOT_START`、`SUBMITTED`、`IN_PROGRESS`、`SUCCESS`、`FAILURE`。
刚提交时通常是 `NOT_START`，轮询只需判断是否已到 `SUCCESS` 或 `FAILURE`，
不要把其他状态当异常。失败原因看 `fail_reason`。

出片耗时实测约 1~2 分钟，建议 5 秒轮询一次。

---

## 4. 取回视频

**没有 webhook 或推送**，只能轮询查询接口。`status` 变成 `SUCCESS` 后，
视频地址就在 `result_url` 字段里。

地址形如：

```
https://aitoken-video.qnaigc.com/1383761809/qvideo-1383761809-1793876091156682924/1.mp4?e=1794480943&token=IDB69r4gi...
```

直接 GET 即可下载，返回 `content-type: video/mp4`。实测 4 秒无声片约
0.8~2.9 MB。

提取地址：

```bash
curl -s -H "Authorization: Bearer sk-xxxx" \
  http://localhost:3000/v1/video/generations/$TASK_ID \
| python -c "import sys,json;print(json.load(sys.stdin)['data']['result_url'])"
```

下载到本地：

```bash
URL=$(curl -s -H "Authorization: Bearer sk-xxxx" \
  http://localhost:3000/v1/video/generations/$TASK_ID \
  | python -c "import sys,json;print(json.load(sys.stdin)['data']['result_url'])")
curl -o output.mp4 "$URL"
```

### 地址会过期

URL 上的 `e` 是过期时间戳，`token` 是签名，缺一个都访问不了。实测签发
时的有效期约 7 天。

**不要把这个 URL 当长期地址存库。** 需要留档就在拿到后立刻下载，转存到
自己的对象存储。过期后只能重新生成，原任务的地址无法续期。

查看某个地址还有多久过期：

```bash
python -c "
import sys,datetime,urllib.parse as p
e=p.parse_qs(p.urlparse(sys.argv[1]).query)['e'][0]
print('过期于', datetime.datetime.fromtimestamp(int(e)))
" "$URL"
```

---

## 5. 计费

```
扣费 = 每秒基准单价 × 时长秒数 × 档位倍率
```

每秒基准单价在后台「运营设置 > 倍率设置」里配置。要按所附 Veo 官方
价目表收费，请将 `veo3.1-fast` 设为 **$0.08/秒**（无声 720p 基准），
`veo3.1` 保持 **$0.20/秒**。代码更新不会自动覆盖后台已有价格。
如果 Fast 仍配置 $0.10，所有 Fast 档位会在下表价格基础上乘 1.25。

| 档位 | Fast 倍率 | Fast 单价（USD/秒） | 标准版倍率 |
|---|---|---|---|
| 无声 720p | 1 | 0.08 | 1 |
| 有声 720p | 1.25 | 0.10 | 2 |
| 无声 1080p | 1.25 | 0.10 | 1 |
| 有声 1080p | 1.5 | 0.12 | 2 |
| 无声 4K | 3.125 | 0.25 | 2 |
| 有声 4K | 3.75 | 0.30 | 3 |

标准版价格保持不变，720p 与 1080p 同价。以上倍率固定在代码中，
后台基准价和分组倍率仍可用于调整实际售价。

| 请求 | 计算 | 费用（未叠加分组倍率） |
|---|---|---|
| Fast，4 秒，无声，720p | 0.08 × 4 × 1 | $0.32 |
| Fast，5 秒，无声，720p | 0.08 × **6** × 1（吸附） | $0.48 |
| Fast，4 秒，有声，720p | 0.08 × 4 × 1.25 | $0.40 |
| Fast，4 秒，有声，1080p | 0.08 × 4 × 1.5 | $0.48 |
| 标准，4 秒，有声，720p | 0.20 × 4 × 2 | $1.60 |

提交时按上述公式预扣，任务失败会退还。

---

## 6. 完整示例

省钱的典型调用——显式指定短时长、关掉声音：

```bash
curl -X POST http://localhost:3000/v1/video/generations \
  -H "Authorization: Bearer sk-xxxx" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "veo3.1-fast",
    "prompt": "a single leaf falling slowly onto water, static camera, soft morning light",
    "duration": 4,
    "size": "1280x720",
    "metadata": {
      "generate_audio": false
    }
  }'
```

轮询到完成：

```bash
TASK_ID=task_xxxx
while true; do
  resp=$(curl -s -H "Authorization: Bearer sk-xxxx" \
    http://localhost:3000/v1/video/generations/$TASK_ID)
  status=$(echo "$resp" | python -c "import sys,json;print(json.load(sys.stdin)['data']['status'])")
  echo "status=$status"
  case "$status" in
    SUCCESS|FAILURE) echo "$resp"; break ;;
  esac
  sleep 5
done
```

---

## 7. 容易踩的坑

**不传时长会按 8 秒收费。** 上游默认出 8 秒，这是最容易超预算的地方。

**不传 `generate_audio` 会按有声收费。** 标准档有声是无声的 2 倍。

**时长只有 4/6/8 三档，中间值向上吸附。** 传 5 秒按 6 秒收，传 7 秒按
8 秒收。想精确控制成本只用这三个值。

**Fast 六档倍率按所附 Veo 官方 USD 定价图设置。** 七牛实际结算价格与
4K 出片支持情况需以渠道为准，本次未提交付费生成任务验证。

**`result_url` 会过期。** 带签名、实测有效期约 7 天，别直接存库当长期
地址，拿到后立刻转存。详见第 4 节。
