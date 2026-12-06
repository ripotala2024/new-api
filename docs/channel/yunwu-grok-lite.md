# 云雾 Grok Imagine Video 1.5 Lite 独立配置

本地模型名：`grok-imagine-video1.5-lite`。
该名称使用云雾单独报价，不改变原有 `grok-imagine-video-1.5-lite` 的适配和计费。

## 渠道与调用

- 渠道类型：xAI（48）。
- Base URL：`https://api.openlux.ai`，不带 `/v1`。
- 模型：`grok-imagine-video1.5-lite`，可从 xAI 模型清单选择。
- 密钥：在渠道设置中填写云雾密钥，不放入源码。
- 不需要配置模型映射；内置 xAI 任务插件在发往云雾时自动使用 `grok-imagine-video-1.5-lite`。通过另一台 New API 转发时，两边需要启用内置 xAI 插件 1.2.1 或更新版本，并登记同一云雾别名。

客户端调用网关统一视频接口，使用**本地网关令牌**：

```bash
curl http://localhost:3000/v1/videos \
  -H "Authorization: Bearer $NEW_API_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "grok-imagine-video1.5-lite",
    "prompt": "一只熊猫在竹林里漫步",
    "metadata": {
      "resolution": "720p",
      "aspect_ratio": "16:9",
      "duration": 5
    }
  }'
```

图生视频增加顶层 `"image": "https://可访问的图片地址"`，也可使用 data URI。
这是网关统一格式；上游原生格式的 `image: {url}` 和顶层 `resolution` 请勿直接照搬。
用返回的公开任务 ID 查询 `/v1/videos/{task_id}`，
视频内容走 `/v1/videos/{task_id}/content`。

## 独立计费规则

以下是用户提供的云雾分组报价，单位为美元：

| 分辨率 | 输出视频单价 | 输入图片单价 |
|---|---|---|
| 480p | 0.00882 / 秒 | 0.00441 / 张 |
| 720p | 0.0132 / 秒 | 0.00441 / 张 |
| 1080p | 0.0618 / 秒 | 0.00441 / 张 |

费用 =（视频秒数 × 对应秒价 + 输入图片数 × 0.00441）× 本地用户分组倍率。
报价本身已经包含截图中的云雾折扣；不要再乘一次 `0.44118`。

该别名默认使用 `tiered_expr`。在模型定价中可编辑对应的计费表达式，
配置键为 `billing_setting.billing_mode` 和 `billing_setting.billing_expr`，
只修改该模型的条目，保留其他模型：

```text
tier("yunwu", (u("seconds") ?? 0) * (u("resolution") == "1080p" ? 0.0618 : u("resolution") == "720p" ? 0.0132 : 0.00882) + (u("input_images") ?? 0) * 0.00441)
```

提交时冻结表达式、用量和分组倍率。完成后用上游 `video.duration` 更新秒数重新结算；
未返回实际时长时保留请求时长。**上游 `cost_in_usd_ticks` 不覆盖该表达式**。
输入图片数来自实际发出的首帧、尾帧、关键帧和参考图片，截断掉的图片不计数。
未指定时长时明确发送 6 秒，避免上游默认时长与预扣不一致。
沿用公共适配器的最长 15 秒限制；参考图模式仍最高 720p。
普通文生/首帧图生模式下，该别名支持向云雾发送 1080p。

## 历史版本真实请求验证（2026-11-06）

下表为通过本地 `:3000` 网关发起的真实请求，分组倍率为 1：

| 请求 | 状态 | 网关最终计费 | 上游返回的原始 ticks |
|---|---|---|---|
| 720p，5 秒，无图 | SUCCESS | $0.06600 | 1,500,000,000 |
| 1080p，1 秒，无图 | SUCCESS | $0.06180 | 1,400,000,000 |
| 480p，1 秒，1 张首帧图 | SUCCESS | $0.01323 | 300,000,000 |

三组均已通过本地 `/content` 代理下载并检查 MP4。
实际画面尺寸依次为 `1280×720`、`1904×1072`、`544×544`（输入首帧是方图）。
这里的 480p/1080p 是请求及定价档位，并非对输出像素尺寸的保证。

这些结果验证了独立配置按指定报价结算，不会被上游原始费用覆盖。
它们不代表对云雾账户实际余额扣款的核对；实际账户成本以云雾账单为准。
参考图、尾帧和关键帧组合尚未做真实调用验证。升级后的插件仍需在独立环境使用测试凭据复跑三笔，核对实际扣费和视频获取。

上述历史验证使用镜像 `new-api-dev:yunwu-grok-lite`，保留已有开发数据库与前端资源。
历史版本的开发启动命令：

```powershell
docker compose -f docker-compose.dev.yml -f docker-compose.override.yml -f .local-tests/yunwu/compose.yml up -d
```

`.local-tests/yunwu/` 是不提交的本地测试产物目录。
本机代理 DNS 将视频域名解析为 `198.18.*`，因此本地 compose 覆盖对
`videos.tpkcur.xyz` 使用经公共 DNS 核验的公网地址；SSRF 防护保持开启。
此域名解析覆盖属于本机环境配置，地址变动时需重新解析更新，不应复制到生产部署。
