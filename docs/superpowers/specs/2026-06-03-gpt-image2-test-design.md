# GPT Image 2 高分辨率图像生成测试脚本设计

## 概述

为 new-api 项目创建一个 Python 测试脚本，用于测试 OpenAI 的 `gpt-image-2` 模型的高分辨率图像生成能力。脚本支持 2K 以上分辨率、灵活的配置方式、自动降级和重试机制。

## 背景

### gpt-image-2 模型介绍

`gpt-image-2` 是 OpenAI 在 2026 年 4 月 21 日发布的最新图像生成模型（ChatGPT Images 2.0），关键特性：
- 支持 1K 到 4K 分辨率
- 首个具备原生推理能力的图像生成模型
- 近乎完美的多语言文本渲染
- LM Arena 图像生成排行榜第一名（+242 Elo 领先）

### 双端点支持

该模型可通过两种 API 端点调用：
1. **主端点**：`/chat/completions`（流式 SSE，需 `response_modalities: ["image"]`）
2. **降级端点**：`/images/generations`（标准 JSON，类似 DALL-E 3）

## 需求

### 功能需求

1. **双端点支持**：优先使用 `/chat/completions`，失败时自动降级到 `/images/generations`
2. **高分辨率生成**：默认 2048x2048（2K），支持最高 4096x4096（4K）
3. **灵活配置**：
   - 通过 `tests/.env` 配置 API 密钥、接入点、默认参数
   - 通过命令行参数覆盖配置（参数优先）
4. **Prompt 输入**：
   - 支持命令行传入单个 prompt
   - 支持从文件读取多个 prompts（批量测试）
5. **自动重试**：网络异常、5xx 错误自动重试，指数退避
6. **统计输出**：成功/失败数、端点使用情况、耗时统计

### 非功能需求

1. **代码风格**：与现有 `test_gemini_flash.py` 保持一致
2. **依赖最小化**：仅使用 `requests`、`python-dotenv` 和标准库
3. **健壮性**：单个 prompt 失败不中断整体流程
4. **可维护性**：清晰的函数划分，约 250-300 行代码

## 架构设计

### 整体流程

```
命令行解析 → 配置加载（.env + args）→ Prompt 准备 → 图像生成循环
                                                      ↓
                                    优先: /chat/completions (SSE 流)
                                                      ↓ 失败
                                    降级: /images/generations (JSON)
                                                      ↓
                                    保存图片 + 统计输出
```

### 核心组件

#### 1. 配置管理

**优先级规则**：命令行参数 > `.env` > 硬编码默认值

**配置项**：

| 配置项 | `.env` 字段 | 命令行参数 | 默认值 |
|--------|------------|-----------|--------|
| API Key | `API_KEY` | N/A（仅 .env） | 必填 |
| Base URL | `BASE_URL` | N/A（仅 .env） | 必填 |
| 模型名称 | `MODEL` | `--model` | `gpt-image-2` |
| 图像尺寸 | `IMAGE_SIZE` | `--size` | `2048` |
| 图像质量 | `IMAGE_QUALITY` | `--quality` | `high` |
| 输出目录 | `CHANNEL_NAME` | `--output-dir` | `default` |
| 最大重试 | `MAX_RETRIES` | `--max-retries` | `3` |

**示例 `.env` 配置**：
```bash
API_KEY=sk-xxx
BASE_URL=https://api.openai.com/v1
MODEL=gpt-image-2
IMAGE_SIZE=2048
IMAGE_QUALITY=high
CHANNEL_NAME=gpt_test
MAX_RETRIES=3
```

#### 2. Prompt 输入

**方式一：命令行单个 prompt**
```bash
python3 test_gpt_image2.py "一只赛博朋克风格的猫"
```

**方式二：从文件读取**
```bash
python3 test_gpt_image2.py --prompts-file prompts.txt
```

**文件格式**：
- 纯文本，每行一个 prompt
- 空行和 `#` 开头的行会被忽略
- UTF-8 编码

示例 `prompts.txt`：
```
# 动物主题
一只橘猫在樱花树下打盹，水彩风格
一只柴犬穿着宇航服漂浮在太空中

# 风景主题
富士山下的樱花大道，日式动漫风格
赛博朋克风格的未来城市夜景
```

#### 3. 双端点调用与降级

**主端点：/chat/completions（流式 SSE）**

请求体：
```json
{
  "model": "gpt-image-2",
  "messages": [
    {"role": "user", "content": "<prompt>"}
  ],
  "response_modalities": ["image"],
  "stream": true,
  "max_tokens": 16384
}
```

响应处理：
- 解析 SSE 流（`data: {...}` 格式）
- 从 `delta.content` 中提取 markdown 格式的 base64 图片
- 正则匹配：`!\[.*?\]\(data:image/[^;]+;base64,[A-Za-z0-9+/=]+\)`

**降级端点：/images/generations（标准 JSON）**

请求体：
```json
{
  "model": "gpt-image-2",
  "prompt": "<prompt>",
  "size": "2048x2048",
  "quality": "high",
  "n": 1,
  "response_format": "b64_json"
}
```

响应处理：
- 直接解析 JSON
- 读取 `data[0].b64_json` 字段

**降级触发条件**（满足任一即降级）：
1. HTTP 状态码 400/404
2. 响应中包含 "not supported" / "invalid endpoint" 等错误信息
3. SSE 流超时（300s 无有效数据）

**降级策略**：
- 同一 prompt 内降级后不再切回主端点
- 降级状态在单个生成任务内保持，下一个 prompt 重新尝试主端点
- 统计输出中记录主端点成功数和降级成功数

#### 4. 重试机制

**可重试错误**：
- HTTP 状态码：5xx、429、408
- 网络异常：`requests.RequestException`
- 流解析失败：超时、格式错误

**不可重试错误**：
- HTTP 400（除降级场景外）
- 认证失败（401、403）
- 配置错误

**重试策略**：
- 指数退避：首次 5s，后续翻倍（5s → 10s → 20s）
- 最大重试次数由 `MAX_RETRIES` 配置（默认 3）
- 重试次数用尽后标记为失败，继续下一个 prompt

#### 5. 输出管理

**目录结构**：
```
tests/
  └─ <output_dir>/        # 从 --output-dir 或 CHANNEL_NAME 或 "default"
      ├─ output_001.jpg
      ├─ output_002.jpg
      ├─ output_003_0.jpg # 同一 prompt 多图时添加子索引
      ├─ output_003_1.jpg
      └─ ...
```

**文件命名**：
- 格式：`output_{索引:03d}[_{子索引}].jpg`
- 索引从 1 开始，对应 prompt 列表顺序
- 同一 prompt 返回多张图时，添加子索引 `_0`, `_1`, `_2`...

**控制台输出示例**：
```
=== GPT Image 2 生成测试 ===
API: https://api.openai.com/v1
模型: gpt-image-2
分辨率: 2048x2048
质量: high
共 5 条提示词，图片保存到 tests/gpt_test

[1/5] 一只赛博朋克风格的猫
  [主端点] 请求中...
  已保存: tests/gpt_test/output_001.jpg (1.2 MB)
  
[2/5] 富士山日出
  [主端点] 请求中...
  [主端点] HTTP 400: endpoint not supported
  [降级] 使用 /images/generations...
  已保存: tests/gpt_test/output_002.jpg (980 KB)

[3/5] 未来城市
  [主端点] 请求中...
  HTTP 500: internal server error
  第 2/3 次重试，等待 10s...
  已保存: tests/gpt_test/output_003.jpg (1.5 MB)

[4/5] 废弃的哥特式教堂
  [主端点] 请求中...
  请求超时
  第 2/3 次重试，等待 10s...
  第 3/3 次重试，等待 20s...
  ❌ 失败: 重试次数用尽

[5/5] 樱花树下的武士
  [主端点] 请求中...
  已保存: tests/gpt_test/output_005.jpg (1.1 MB)

=== 测试完成 ===
成功: 4 | 失败: 1 | 总计: 5
主端点成功: 3 | 降级成功: 1
总耗时: 125.3s
```

## 实现细节

### 代码结构

```python
# 文件：tests/test_gpt_image2.py

# 1. 文件头
"""
测试脚本：通过 OpenAI 兼容协议调用 gpt-image-2 生成 2K 以上高分辨率图像
支持双端点（/chat/completions 优先，降级到 /images/generations）
读取 tests/.env 中的 API_KEY 和 BASE_URL
"""

# 2. 导入依赖
import argparse
import base64
import json
import os
import re
import time
from typing import List, Optional, Tuple
import requests
from dotenv import load_dotenv

# 3. 常量定义
RETRY_BACKOFF = 5  # 首次重试等待秒数
TIMEOUT = (10, 300)  # 连接超时 10s，读取超时 300s

# 4. 辅助函数
def _is_retryable(status_code: int) -> bool:
    """判断 HTTP 状态码是否值得重试"""
    
def _extract_base64_images(content: str) -> List[str]:
    """从 markdown 内容中提取 base64 图片"""
    
def _should_fallback(status_code: int, response_text: str) -> bool:
    """判断是否应该降级到 /images/generations"""

# 5. 配置管理
def load_config(args: argparse.Namespace) -> dict:
    """合并 .env 和命令行参数，返回最终配置字典"""

# 6. Prompt 准备
def load_prompts(args: argparse.Namespace) -> List[str]:
    """从命令行参数或文件加载 prompts 列表"""

# 7. 主端点调用
def generate_via_chat_completions(
    prompt: str, 
    config: dict
) -> Tuple[bool, Optional[List[bytes]]]:
    """
    通过 /chat/completions 生成图像（流式 SSE）
    返回: (成功标志, 图片字节数组列表 or None)
    """

# 8. 降级端点调用
def generate_via_images_api(
    prompt: str, 
    config: dict
) -> Tuple[bool, Optional[List[bytes]]]:
    """
    通过 /images/generations 生成图像（标准 JSON）
    返回: (成功标志, 图片字节数组列表 or None)
    """

# 9. 统一生成接口（带重试 + 降级）
def generate_image(
    prompt: str, 
    index: int, 
    total: int, 
    config: dict
) -> Tuple[int, Optional[str]]:
    """
    尝试生成单张图片，自动重试和降级
    返回: (保存的图片数量, 使用的端点类型 'chat'|'images'|None)
    """

# 10. 图片保存
def save_images(
    image_bytes_list: List[bytes], 
    index: int, 
    output_dir: str
) -> int:
    """保存图片到文件，返回保存的文件数"""

# 11. 主流程
def main():
    """解析参数 → 加载配置 → 循环生成 → 输出统计"""

# 12. 入口
if __name__ == "__main__":
    main()
```

### 核心函数逻辑

#### generate_image() - 统一生成接口

```python
def generate_image(prompt, index, total, config):
    print(f"\n[{index}/{total}] {prompt}")
    
    use_fallback = False
    
    for attempt in range(1, config['max_retries'] + 1):
        # 等待重试
        if attempt > 1:
            wait = RETRY_BACKOFF * (2 ** (attempt - 2))
            print(f"  第 {attempt}/{config['max_retries']} 次重试，等待 {wait}s...")
            time.sleep(wait)
        
        # 选择端点
        if not use_fallback:
            print("  [主端点] 请求中...")
            success, images = generate_via_chat_completions(prompt, config)
            
            # 检查是否需要降级
            if not success and _should_fallback(...):
                print("  [降级] 使用 /images/generations...")
                use_fallback = True
                continue
        else:
            print("  [降级] 请求中...")
            success, images = generate_via_images_api(prompt, config)
        
        # 成功则保存
        if success and images:
            count = save_images(images, index, config['output_dir'])
            endpoint_type = 'images' if use_fallback else 'chat'
            return count, endpoint_type
        
        # 失败且不可重试，直接退出
        if not success and not _is_retryable(...):
            break
    
    print("  ❌ 失败: 重试次数用尽")
    return 0, None
```

#### generate_via_chat_completions() - 主端点调用

```python
def generate_via_chat_completions(prompt, config):
    try:
        resp = requests.post(
            f"{config['base_url']}/chat/completions",
            headers={
                "Content-Type": "application/json",
                "Authorization": f"Bearer {config['api_key']}",
            },
            json={
                "model": config['model'],
                "messages": [{"role": "user", "content": prompt}],
                "response_modalities": ["image"],
                "stream": True,
                "max_tokens": 16384,
            },
            stream=True,
            timeout=TIMEOUT,
        )
        
        if resp.status_code != 200:
            print(f"  [主端点] HTTP {resp.status_code}: {resp.text[:200]}")
            return False, None
        
        # 解析 SSE 流
        content = ""
        for line in resp.iter_lines(decode_unicode=True):
            if not line or not line.startswith("data: "):
                continue
            data_str = line[6:]
            if data_str == "[DONE]":
                break
            
            chunk = json.loads(data_str)
            choices = chunk.get("choices", [])
            if choices:
                delta = choices[0].get("delta", {})
                if delta.get("content"):
                    content += delta["content"]
        
        # 提取 base64 图片
        images_b64 = _extract_base64_images(content)
        if not images_b64:
            print(f"  未返回图片，回复: {content[:100]}")
            return False, None
        
        # 解码为字节数组
        images_bytes = [base64.b64decode(img.split(",", 1)[1]) for img in images_b64]
        return True, images_bytes
        
    except requests.RequestException as e:
        print(f"  请求异常: {e}")
        return False, None
```

#### generate_via_images_api() - 降级端点调用

```python
def generate_via_images_api(prompt, config):
    try:
        resp = requests.post(
            f"{config['base_url']}/images/generations",
            headers={
                "Content-Type": "application/json",
                "Authorization": f"Bearer {config['api_key']}",
            },
            json={
                "model": config['model'],
                "prompt": prompt,
                "size": f"{config['size']}x{config['size']}",
                "quality": config['quality'],
                "n": 1,
                "response_format": "b64_json",
            },
            timeout=TIMEOUT,
        )
        
        if resp.status_code != 200:
            print(f"  [降级] HTTP {resp.status_code}: {resp.text[:200]}")
            return False, None
        
        data = resp.json()
        images_b64 = [item['b64_json'] for item in data.get('data', [])]
        if not images_b64:
            return False, None
        
        images_bytes = [base64.b64decode(img) for img in images_b64]
        return True, images_bytes
        
    except requests.RequestException as e:
        print(f"  请求异常: {e}")
        return False, None
```

### 命令行参数解析

```python
def main():
    parser = argparse.ArgumentParser(
        description="GPT Image 2 高分辨率图像生成测试"
    )
    parser.add_argument(
        "prompt",
        nargs="?",
        help="单个图像生成提示词"
    )
    parser.add_argument(
        "--prompts-file",
        help="包含多个提示词的文本文件路径（每行一个）"
    )
    parser.add_argument(
        "--size",
        type=int,
        help="图像尺寸（正方形边长，如 2048、3072、4096）"
    )
    parser.add_argument(
        "--quality",
        choices=["standard", "high"],
        help="图像质量"
    )
    parser.add_argument(
        "--output-dir",
        help="输出目录名（相对于 tests/）"
    )
    parser.add_argument(
        "--model",
        help="模型名称"
    )
    parser.add_argument(
        "--max-retries",
        type=int,
        help="最大重试次数"
    )
    
    args = parser.parse_args()
    
    # 验证：必须提供 prompt 或 prompts-file 之一
    if not args.prompt and not args.prompts_file:
        parser.error("必须提供 prompt 或 --prompts-file 之一")
    
    # ... 后续流程
```

## 测试验证

### 测试用例

1. **单 prompt 生成（主端点成功）**
   ```bash
   python3 test_gpt_image2.py "一只橘猫在樱花树下打盹，水彩风格"
   ```
   预期：生成 `tests/default/output_001.jpg`

2. **多 prompt 批量生成**
   ```bash
   python3 test_gpt_image2.py --prompts-file prompts.txt
   ```
   预期：按文件内容逐个生成，编号递增

3. **自定义分辨率和输出目录**
   ```bash
   python3 test_gpt_image2.py \
     --size 4096 \
     --quality high \
     --output-dir my_test \
     "赛博朋克风格的未来城市"
   ```
   预期：生成 4K 图像到 `tests/my_test/`

4. **主端点失败时降级**
   - 模拟：修改代码暂时让主端点返回 400
   - 预期：控制台显示降级信息，成功生成图像，统计显示"降级成功: 1"

5. **网络异常时重试**
   - 模拟：修改代码在第一次请求时抛出 `requests.Timeout`
   - 预期：自动重试，最终成功或达到重试上限

### 验收标准

- ✅ 成功调用 `/chat/completions` 生成 2K 图像
- ✅ 主端点失败时自动降级到 `/images/generations`
- ✅ 支持从命令行和文件读取 prompts
- ✅ 支持自定义分辨率（2048/3072/4096）
- ✅ 配置优先级正确（命令行 > .env > 默认值）
- ✅ 输出目录优先级正确（--output-dir > CHANNEL_NAME > "default"）
- ✅ 网络异常时自动重试，指数退避
- ✅ 控制台输出清晰，包含详细统计

## 风险与限制

### 已知限制

1. **单端点检测限制**：首次调用时才能判断主端点是否可用，无法预先检测
2. **流式超时判断**：SSE 流中间断开可能需要等待完整 timeout 才能检测
3. **图片格式固定**：统一保存为 JPG，不支持 PNG 或 WebP

### 风险缓解

1. **API 变更风险**：
   - 主端点 SSE 格式变化 → 降级到 `/images/generations` 仍可用
   - 降级端点废弃 → 代码清晰标注端点逻辑，易于替换

2. **配额限制**：
   - 批量测试可能触发 rate limit → 已实现 429 自动重试
   - 建议分批次运行大量 prompts

3. **磁盘空间**：
   - 4K 图像约 2-4 MB，100 张约 200-400 MB
   - 建议定期清理测试输出目录

## 后续扩展

可选的增强功能（不在本次范围内）：

1. **非正方形尺寸**：支持 `--width` 和 `--height` 分别指定
2. **批量生成参数**：支持 `--batch-size` 控制并发请求数
3. **图片格式选择**：支持 `--format` 指定 JPG/PNG/WebP
4. **元数据记录**：保存 JSON 文件记录 prompt、参数、耗时等
5. **进度恢复**：支持中断后从失败的 prompt 继续

## 总结

本设计提供了一个轻量级、健壮的 `gpt-image-2` 测试脚本，核心特性：
- ✅ 双端点支持（主端点 + 降级）
- ✅ 灵活配置（.env + 命令行）
- ✅ 自动重试与降级
- ✅ 清晰的输出与统计
- ✅ 与现有测试脚本风格一致

预估代码量：250-300 行，纯 Python 实现，无外部服务依赖。

---

**Why：为什么选择这个设计**

1. **双端点策略**：主端点失败时自动降级，保证测试可用性，同时优先验证最新的 `/chat/completions` 能力
2. **轻量级实现**：仅用 `requests` 库，避免依赖 SDK 对新模型的支持进度，完全掌控调用逻辑
3. **配置灵活性**：三层优先级满足不同场景（团队共享 .env、个人测试参数、默认值）

**How to apply：如何使用**

1. 在 `tests/.env` 中配置 `API_KEY` 和 `BASE_URL`
2. 单图测试：`python3 test_gpt_image2.py "测试 prompt"`
3. 批量测试：准备 `prompts.txt`，运行 `python3 test_gpt_image2.py --prompts-file prompts.txt`
4. 查看 `tests/<output_dir>/` 目录下的生成图片
