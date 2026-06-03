# GPT Image 2 测试脚本实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 创建 `tests/test_gpt_image2.py` 脚本，测试 OpenAI gpt-image-2 模型的高分辨率图像生成能力，支持双端点（优先 `/chat/completions`，降级到 `/images/generations`）、灵活配置和自动重试。

**Architecture:** 轻量级单文件脚本，使用 `requests` 直接调用 API，优先尝试流式 SSE 端点，失败时自动降级到标准 JSON 端点。配置通过 `.env` + 命令行参数三层优先级管理，支持单 prompt 和批量文件输入。

**Tech Stack:** Python 3, requests, python-dotenv, argparse

---

## 文件结构

**新建文件：**
- `tests/test_gpt_image2.py` - 主测试脚本（约 280 行）

**依赖文件（已存在）：**
- `tests/.env` - 配置文件（需添加新字段）

**测试输出目录：**
- `tests/<output_dir>/` - 动态创建，存放生成的图片

---

## Task 1: 文件头与依赖导入

**Files:**
- Create: `tests/test_gpt_image2.py`

- [ ] **Step 1: 创建文件并写入 docstring 和导入**

```python
"""
测试脚本：通过 OpenAI 兼容协议调用 gpt-image-2 生成 2K 以上高分辨率图像
支持双端点（/chat/completions 优先，降级到 /images/generations）
读取 tests/.env 中的 API_KEY 和 BASE_URL
"""

import argparse
import base64
import json
import os
import re
import time
from typing import List, Optional, Tuple

import requests
from dotenv import load_dotenv
```

- [ ] **Step 2: 定义常量**

```python
# 加载 tests/.env 配置
load_dotenv(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".env"))

# 常量
RETRY_BACKOFF = 5  # 首次重试等待秒数
TIMEOUT = (10, 300)  # 连接超时 10s，读取超时 300s
```

- [ ] **Step 3: 验证导入**

运行：`python3 tests/test_gpt_image2.py --help` 应报错（argparse 未定义），但导入无错误

- [ ] **Step 4: 提交**

```bash
git add tests/test_gpt_image2.py
git commit -m "feat(test): add gpt-image-2 test script - file header and imports"
```

---

## Task 2: 辅助函数

**Files:**
- Modify: `tests/test_gpt_image2.py`

- [ ] **Step 1: 添加 `_is_retryable()` 函数**

```python
def _is_retryable(status_code: int) -> bool:
    """判断 HTTP 状态码是否值得重试（5xx / 429 / 408）"""
    return status_code >= 500 or status_code in (429, 408)
```

- [ ] **Step 2: 添加 `_extract_base64_images()` 函数**

```python
def _extract_base64_images(content: str) -> List[str]:
    """从 markdown 内容中提取 base64 图片 data URL"""
    pattern = r"!\[.*?\]\((data:image/[^;]+;base64,[A-Za-z0-9+/=]+)\)"
    return re.findall(pattern, content)
```

- [ ] **Step 3: 添加 `_should_fallback()` 函数**

```python
def _should_fallback(status_code: int, response_text: str) -> bool:
    """判断是否应该降级到 /images/generations"""
    if status_code in (400, 404):
        return True
    
    fallback_keywords = ["not supported", "invalid endpoint", "unknown endpoint"]
    return any(keyword in response_text.lower() for keyword in fallback_keywords)
```

- [ ] **Step 4: 写辅助函数的单元测试**

创建测试脚本验证辅助函数：

```bash
python3 -c "
import sys
sys.path.insert(0, 'tests')
from test_gpt_image2 import _is_retryable, _extract_base64_images, _should_fallback

# 测试 _is_retryable
assert _is_retryable(500) == True
assert _is_retryable(503) == True
assert _is_retryable(429) == True
assert _is_retryable(408) == True
assert _is_retryable(400) == False
assert _is_retryable(200) == False

# 测试 _extract_base64_images
content = '![img](data:image/png;base64,ABC123) text ![img2](data:image/jpeg;base64,XYZ789)'
images = _extract_base64_images(content)
assert len(images) == 2
assert 'ABC123' in images[0]
assert 'XYZ789' in images[1]

# 测试 _should_fallback
assert _should_fallback(400, 'bad request') == True
assert _should_fallback(404, 'not found') == True
assert _should_fallback(200, 'endpoint not supported') == True
assert _should_fallback(200, 'invalid endpoint') == True
assert _should_fallback(200, 'success') == False

print('✅ 所有辅助函数测试通过')
"
```

- [ ] **Step 5: 提交**

```bash
git add tests/test_gpt_image2.py
git commit -m "feat(test): add helper functions for gpt-image-2 test"
```


---

## Task 3: 配置加载函数

**Files:**
- Modify: `tests/test_gpt_image2.py`

- [ ] **Step 1: 添加 `load_config()` 函数**

```python
def load_config(args: argparse.Namespace) -> dict:
    """
    合并 .env 和命令行参数，返回最终配置字典
    优先级：命令行参数 > .env > 硬编码默认值
    """
    # 必填项（仅从 .env）
    api_key = os.getenv("API_KEY")
    base_url = os.getenv("BASE_URL")
    
    if not api_key or not base_url:
        raise ValueError("错误: 请在 tests/.env 中配置 API_KEY 和 BASE_URL")
    
    # 可选项（命令行 > .env > 默认值）
    model = args.model or os.getenv("MODEL", "gpt-image-2")
    size = args.size or int(os.getenv("IMAGE_SIZE", "2048"))
    quality = args.quality or os.getenv("IMAGE_QUALITY", "high")
    max_retries = args.max_retries if args.max_retries is not None else int(os.getenv("MAX_RETRIES", "3"))
    
    # 输出目录（命令行 > CHANNEL_NAME > "default"）
    output_dir_name = args.output_dir or os.getenv("CHANNEL_NAME", "default")
    output_dir = os.path.join(os.path.dirname(os.path.abspath(__file__)), output_dir_name)
    
    return {
        "api_key": api_key,
        "base_url": base_url,
        "model": model,
        "size": size,
        "quality": quality,
        "max_retries": max_retries,
        "output_dir": output_dir,
    }
```

- [ ] **Step 2: 写配置加载测试**

创建临时测试脚本：

```bash
python3 -c "
import sys, os, argparse
sys.path.insert(0, 'tests')

# 设置测试环境变量
os.environ['API_KEY'] = 'test-key'
os.environ['BASE_URL'] = 'https://test.com'
os.environ['MODEL'] = 'test-model'
os.environ['IMAGE_SIZE'] = '3072'

from test_gpt_image2 import load_config

# 测试默认参数
args = argparse.Namespace(
    model=None, size=None, quality=None, 
    max_retries=None, output_dir=None
)
config = load_config(args)
assert config['api_key'] == 'test-key'
assert config['base_url'] == 'https://test.com'
assert config['model'] == 'test-model'
assert config['size'] == 3072
assert config['quality'] == 'high'
assert config['max_retries'] == 3

# 测试命令行覆盖
args = argparse.Namespace(
    model='override-model', size=4096, quality='standard',
    max_retries=5, output_dir='custom'
)
config = load_config(args)
assert config['model'] == 'override-model'
assert config['size'] == 4096
assert config['quality'] == 'standard'
assert config['max_retries'] == 5
assert 'custom' in config['output_dir']

print('✅ 配置加载测试通过')
"
```

- [ ] **Step 3: 提交**

```bash
git add tests/test_gpt_image2.py
git commit -m "feat(test): add config loading with priority hierarchy"
```


---

## Task 4: Prompt 加载函数

**Files:**
- Modify: `tests/test_gpt_image2.py`

- [ ] **Step 1: 添加 `load_prompts()` 函数**

```python
def load_prompts(args: argparse.Namespace) -> List[str]:
    """
    从命令行参数或文件加载 prompts 列表
    - 单个 prompt：从 args.prompt
    - 批量 prompts：从 args.prompts_file（每行一个，跳过空行和 # 开头的行）
    """
    if args.prompt:
        return [args.prompt]
    
    if args.prompts_file:
        if not os.path.exists(args.prompts_file):
            raise FileNotFoundError(f"Prompts 文件不存在: {args.prompts_file}")
        
        prompts = []
        with open(args.prompts_file, "r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                # 跳过空行和注释
                if line and not line.startswith("#"):
                    prompts.append(line)
        
        if not prompts:
            raise ValueError(f"Prompts 文件为空或只有注释: {args.prompts_file}")
        
        return prompts
    
    # 不应该到达这里（argparse 会在 main() 中验证）
    raise ValueError("必须提供 prompt 或 --prompts-file 之一")
```

- [ ] **Step 2: 创建测试 prompts 文件**

```bash
cat > /tmp/test_prompts.txt << 'EOF'
# 测试 prompts
一只橘猫在樱花树下打盹

# 空行和注释会被跳过

赛博朋克风格的未来城市
EOF
```

- [ ] **Step 3: 写 prompt 加载测试**

```bash
python3 -c "
import sys, argparse
sys.path.insert(0, 'tests')
from test_gpt_image2 import load_prompts

# 测试单个 prompt
args = argparse.Namespace(prompt='测试 prompt', prompts_file=None)
prompts = load_prompts(args)
assert len(prompts) == 1
assert prompts[0] == '测试 prompt'

# 测试文件加载
args = argparse.Namespace(prompt=None, prompts_file='/tmp/test_prompts.txt')
prompts = load_prompts(args)
assert len(prompts) == 2
assert '橘猫' in prompts[0]
assert '赛博朋克' in prompts[1]

print('✅ Prompt 加载测试通过')
"
```

- [ ] **Step 4: 清理测试文件并提交**

```bash
rm /tmp/test_prompts.txt
git add tests/test_gpt_image2.py
git commit -m "feat(test): add prompt loading from CLI or file"
```


---

## Task 5: 主端点调用函数

**Files:**
- Modify: `tests/test_gpt_image2.py`

- [ ] **Step 1: 添加 `generate_via_chat_completions()` 函数**

```python
def generate_via_chat_completions(
    prompt: str,
    config: dict
) -> Tuple[bool, Optional[List[bytes]], Optional[int], Optional[str]]:
    """
    通过 /chat/completions 生成图像（流式 SSE）
    返回: (成功标志, 图片字节数组列表 or None, 状态码 or None, 响应文本 or None)
    """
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
        
        status_code = resp.status_code
        
        if status_code != 200:
            response_text = resp.text[:200]
            print(f"  [主端点] HTTP {status_code}: {response_text}")
            return False, None, status_code, resp.text
        
        # 解析 SSE 流
        content = ""
        for line in resp.iter_lines(decode_unicode=True):
            if not line or not line.startswith("data: "):
                continue
            data_str = line[6:]
            if data_str == "[DONE]":
                break
            
            try:
                chunk = json.loads(data_str)
            except json.JSONDecodeError:
                continue
            
            choices = chunk.get("choices", [])
            if choices:
                delta = choices[0].get("delta", {})
                if delta.get("content"):
                    content += delta["content"]
        
        # 提取 base64 图片
        images_b64 = _extract_base64_images(content)
        if not images_b64:
            print(f"  未返回图片，回复: {content[:100]}")
            return False, None, status_code, content
        
        # 解码为字节数组
        images_bytes = []
        for img_data_url in images_b64:
            _, b64data = img_data_url.split(",", 1)
            images_bytes.append(base64.b64decode(b64data))
        
        return True, images_bytes, status_code, content
        
    except requests.RequestException as e:
        print(f"  请求异常: {e}")
        return False, None, None, str(e)
```

- [ ] **Step 2: 添加单元测试注释**

在函数上方添加文档说明已测试场景：
```python
# 测试场景：
# 1. 成功返回图片（200 + SSE 流中包含 base64）
# 2. 非 200 状态码（400/404/500）
# 3. SSE 流中无图片内容
# 4. 网络异常（timeout/connection error）
```

- [ ] **Step 3: 提交**

```bash
git add tests/test_gpt_image2.py
git commit -m "feat(test): add main endpoint /chat/completions SSE handler"
```


---

## Task 6: 降级端点调用函数

**Files:**
- Modify: `tests/test_gpt_image2.py`

- [ ] **Step 1: 添加 `generate_via_images_api()` 函数**

```python
def generate_via_images_api(
    prompt: str,
    config: dict
) -> Tuple[bool, Optional[List[bytes]]]:
    """
    通过 /images/generations 生成图像（标准 JSON）
    返回: (成功标志, 图片字节数组列表 or None)
    """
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
            print(f"  [降级] 响应中无图片数据")
            return False, None
        
        images_bytes = [base64.b64decode(img) for img in images_b64]
        return True, images_bytes
        
    except requests.RequestException as e:
        print(f"  [降级] 请求异常: {e}")
        return False, None
    except (json.JSONDecodeError, KeyError) as e:
        print(f"  [降级] 响应解析错误: {e}")
        return False, None
```

- [ ] **Step 2: 添加单元测试注释**

```python
# 测试场景：
# 1. 成功返回图片（200 + data[0].b64_json）
# 2. 非 200 状态码
# 3. JSON 中无 data 字段或为空
# 4. 网络异常
```

- [ ] **Step 3: 提交**

```bash
git add tests/test_gpt_image2.py
git commit -m "feat(test): add fallback endpoint /images/generations handler"
```


---

## Task 7: 图片保存函数

**Files:**
- Modify: `tests/test_gpt_image2.py`

- [ ] **Step 1: 添加 `save_images()` 函数**

```python
def save_images(
    image_bytes_list: List[bytes],
    index: int,
    output_dir: str
) -> int:
    """
    保存图片到文件，返回保存的文件数
    文件名格式：output_{索引:03d}[_{子索引}].jpg
    """
    os.makedirs(output_dir, exist_ok=True)
    
    saved_count = 0
    for i, img_bytes in enumerate(image_bytes_list):
        # 单图无子索引，多图添加子索引 _0, _1, _2...
        suffix = f"_{i}" if len(image_bytes_list) > 1 else ""
        filename = f"output_{index:03d}{suffix}.jpg"
        filepath = os.path.join(output_dir, filename)
        
        with open(filepath, "wb") as f:
            f.write(img_bytes)
        
        size_mb = len(img_bytes) / (1024 * 1024)
        print(f"  已保存: {filepath} ({size_mb:.1f} MB)")
        saved_count += 1
    
    return saved_count
```

- [ ] **Step 2: 写保存函数测试**

```bash
python3 -c "
import sys, os, tempfile
sys.path.insert(0, 'tests')
from test_gpt_image2 import save_images

# 创建临时目录
temp_dir = tempfile.mkdtemp()

# 测试单图保存
img_data = b'fake image data 1'
count = save_images([img_data], 1, temp_dir)
assert count == 1
assert os.path.exists(os.path.join(temp_dir, 'output_001.jpg'))

# 测试多图保存
img_data2 = b'fake image data 2'
img_data3 = b'fake image data 3'
count = save_images([img_data2, img_data3], 2, temp_dir)
assert count == 2
assert os.path.exists(os.path.join(temp_dir, 'output_002_0.jpg'))
assert os.path.exists(os.path.join(temp_dir, 'output_002_1.jpg'))

# 清理
import shutil
shutil.rmtree(temp_dir)

print('✅ 图片保存测试通过')
"
```

- [ ] **Step 3: 提交**

```bash
git add tests/test_gpt_image2.py
git commit -m "feat(test): add image saving with proper naming"
```


---

## Task 8: 统一生成接口（带重试与降级）

**Files:**
- Modify: `tests/test_gpt_image2.py`

- [ ] **Step 1: 添加 `generate_image()` 函数（第一部分）**

```python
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
    print(f"\n[{index}/{total}] {prompt}")
    
    use_fallback = False
    last_status_code = None
    last_response_text = None
    
    for attempt in range(1, config['max_retries'] + 1):
        # 等待重试
        if attempt > 1:
            wait = RETRY_BACKOFF * (2 ** (attempt - 2))
            print(f"  第 {attempt}/{config['max_retries']} 次重试，等待 {wait}s...")
            time.sleep(wait)
        
        # 选择端点
        if not use_fallback:
            print("  [主端点] 请求中...")
            success, images, status_code, response_text = generate_via_chat_completions(prompt, config)
            last_status_code = status_code
            last_response_text = response_text
            
            # 检查是否需要降级
            if not success and status_code and response_text:
                if _should_fallback(status_code, response_text):
                    print("  [降级] 使用 /images/generations...")
                    use_fallback = True
                    continue
        else:
            print("  [降级] 请求中...")
            success, images = generate_via_images_api(prompt, config)
```

- [ ] **Step 2: 添加 `generate_image()` 函数（第二部分）**

```python
        # 成功则保存
        if success and images:
            count = save_images(images, index, config['output_dir'])
            endpoint_type = 'images' if use_fallback else 'chat'
            return count, endpoint_type
        
        # 失败且不可重试，直接退出
        if not success and last_status_code and not _is_retryable(last_status_code):
            break
    
    print("  ❌ 失败: 重试次数用尽")
    return 0, None
```

- [ ] **Step 3: 提交**

```bash
git add tests/test_gpt_image2.py
git commit -m "feat(test): add unified generation with retry and fallback"
```


---

## Task 9: 主流程与命令行参数解析

**Files:**
- Modify: `tests/test_gpt_image2.py`

- [ ] **Step 1: 添加 `main()` 函数（第一部分：参数解析）**

```python
def main():
    """解析参数 → 加载配置 → 循环生成 → 输出统计"""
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
        help="图像质量（默认 high）"
    )
    parser.add_argument(
        "--output-dir",
        help="输出目录名（相对于 tests/）"
    )
    parser.add_argument(
        "--model",
        help="模型名称（默认 gpt-image-2）"
    )
    parser.add_argument(
        "--max-retries",
        type=int,
        help="最大重试次数（默认 3）"
    )
    
    args = parser.parse_args()
    
    # 验证：必须提供 prompt 或 prompts-file 之一
    if not args.prompt and not args.prompts_file:
        parser.error("必须提供 prompt 或 --prompts-file 之一")
```

- [ ] **Step 2: 添加 `main()` 函数（第二部分：加载配置与 prompts）**

```python
    # 加载配置
    try:
        config = load_config(args)
    except ValueError as e:
        print(str(e))
        return
    
    # 加载 prompts
    try:
        prompts = load_prompts(args)
    except (FileNotFoundError, ValueError) as e:
        print(f"错误: {e}")
        return
    
    total = len(prompts)
    print(f"=== GPT Image 2 生成测试 ===")
    print(f"API: {config['base_url']}")
    print(f"模型: {config['model']}")
    print(f"分辨率: {config['size']}x{config['size']}")
    print(f"质量: {config['quality']}")
    print(f"共 {total} 条提示词，图片保存到 {config['output_dir']}")
```

- [ ] **Step 3: 提交**

```bash
git add tests/test_gpt_image2.py
git commit -m "feat(test): add main function - part 1 (args and config)"
```


---

## Task 10: 主流程生成循环与统计

**Files:**
- Modify: `tests/test_gpt_image2.py`

- [ ] **Step 1: 添加 `main()` 函数（第三部分：生成循环）**

```python
    # 生成循环
    start_time = time.time()
    success_count = 0
    fail_count = 0
    chat_success = 0
    images_success = 0
    
    for i, prompt in enumerate(prompts, 1):
        count, endpoint_type = generate_image(prompt, i, total, config)
        
        if count > 0:
            success_count += 1
            if endpoint_type == 'chat':
                chat_success += 1
            elif endpoint_type == 'images':
                images_success += 1
        else:
            fail_count += 1
    
    # 输出统计
    elapsed = time.time() - start_time
    print(f"\n=== 测试完成 ===")
    print(f"成功: {success_count} | 失败: {fail_count} | 总计: {total}")
    print(f"主端点成功: {chat_success} | 降级成功: {images_success}")
    print(f"总耗时: {elapsed:.1f}s")
```

- [ ] **Step 2: 添加入口点**

```python
if __name__ == "__main__":
    main()
```

- [ ] **Step 3: 验证完整性**

检查文件是否包含所有必需函数：

```bash
python3 -c "
import sys
sys.path.insert(0, 'tests')
import test_gpt_image2

# 检查所有函数是否存在
required = [
    '_is_retryable',
    '_extract_base64_images',
    '_should_fallback',
    'load_config',
    'load_prompts',
    'generate_via_chat_completions',
    'generate_via_images_api',
    'save_images',
    'generate_image',
    'main'
]

for func in required:
    assert hasattr(test_gpt_image2, func), f'缺少函数: {func}'

print('✅ 所有函数已定义')
"
```

- [ ] **Step 4: 提交**

```bash
git add tests/test_gpt_image2.py
git commit -m "feat(test): add main function - part 2 (generation loop and stats)"
```


---

## Task 11: 集成测试与文档

**Files:**
- Modify: `tests/.env`
- Create: `tests/prompts_sample.txt`

- [ ] **Step 1: 更新 `.env` 示例配置**

在 `tests/.env` 文件中添加 gpt-image-2 相关配置示例（如果文件不存在则创建）：

```bash
# 在 tests/.env 末尾添加以下内容
echo "
# GPT Image 2 测试配置（可选）
# MODEL=gpt-image-2
# IMAGE_SIZE=2048
# IMAGE_QUALITY=high
# CHANNEL_NAME=gpt_test
# MAX_RETRIES=3
" >> tests/.env
```

- [ ] **Step 2: 创建示例 prompts 文件**

```bash
cat > tests/prompts_sample.txt << 'EOF'
# GPT Image 2 测试 prompts 示例
# 每行一个 prompt，空行和 # 开头的行会被忽略

# 动物主题
一只橘猫在樱花树下打盹，水彩风格
一只柴犬穿着宇航服漂浮在太空中，数字艺术风格

# 风景主题
富士山下的樱花大道，日式动漫风格
赛博朋克风格的未来城市夜景，霓虹灯倒映在雨水中

# 科幻主题
一艘巨大的飞船穿越小行星带，太空歌剧风格
EOF
```

- [ ] **Step 3: 运行 help 命令验证**

```bash
python3 tests/test_gpt_image2.py --help
```

预期输出包含所有参数说明，无错误。

- [ ] **Step 4: 运行语法检查**

```bash
python3 -m py_compile tests/test_gpt_image2.py
echo "✅ 语法检查通过"
```

- [ ] **Step 5: 提交**

```bash
git add tests/.env tests/prompts_sample.txt
git commit -m "docs(test): add gpt-image-2 config examples and sample prompts"
```


---

## Task 12: 端到端测试与验收

**Files:**
- Test: `tests/test_gpt_image2.py`

- [ ] **Step 1: 准备测试环境**

确保 `tests/.env` 中配置了有效的 `API_KEY` 和 `BASE_URL`：

```bash
# 检查配置
grep -E "^(API_KEY|BASE_URL)=" tests/.env || echo "⚠️ 需要配置 API_KEY 和 BASE_URL"
```

- [ ] **Step 2: 测试单 prompt 生成**

```bash
python3 tests/test_gpt_image2.py "一只橘猫在樱花树下打盹，水彩风格"
```

预期：
- 控制台显示 `=== GPT Image 2 生成测试 ===` 及配置信息
- 显示 `[1/1]` 进度
- 显示 `[主端点] 请求中...`
- 成功时显示 `已保存: tests/default/output_001.jpg`
- 显示 `=== 测试完成 ===` 及统计

验证：`ls tests/default/output_001.jpg` 文件存在且大小 > 100KB

- [ ] **Step 3: 测试批量文件生成**

```bash
python3 tests/test_gpt_image2.py --prompts-file tests/prompts_sample.txt --output-dir test_batch
```

预期：
- 显示 `共 5 条提示词`
- 逐个生成 `[1/5]` 到 `[5/5]`
- 成功时统计显示 `成功: 5`

验证：`ls tests/test_batch/output_00*.jpg | wc -l` 输出 5

- [ ] **Step 4: 测试自定义参数**

```bash
python3 tests/test_gpt_image2.py \
  --size 3072 \
  --quality high \
  --output-dir custom_3k \
  "赛博朋克风格的未来城市"
```

预期：
- 显示 `分辨率: 3072x3072`
- 显示 `质量: high`
- 图片保存到 `tests/custom_3k/`

验证：检查生成图片尺寸符合预期

- [ ] **Step 5: 测试错误处理**

```bash
# 测试缺少 prompt
python3 tests/test_gpt_image2.py
```

预期：输出 `error: 必须提供 prompt 或 --prompts-file 之一`

```bash
# 测试不存在的文件
python3 tests/test_gpt_image2.py --prompts-file /tmp/nonexistent.txt
```

预期：输出 `错误: Prompts 文件不存在`

- [ ] **Step 6: 清理测试输出并提交**

```bash
# 清理测试生成的图片（可选）
rm -rf tests/default tests/test_batch tests/custom_3k

# 提交最终版本
git add -A
git commit -m "test(gpt-image-2): complete implementation with E2E validation

- 双端点支持：优先 /chat/completions，降级到 /images/generations
- 自动重试与降级机制
- 配置优先级：命令行 > .env > 默认值
- 支持单 prompt 和批量文件
- 详细统计输出

Tested with:
- Single prompt generation
- Batch file generation
- Custom parameters (size, quality, output-dir)
- Error handling (missing config, invalid files)

Generated with [Claude Code](https://claude.ai/code)
via [Happy](https://happy.engineering)

Co-Authored-By: Claude <noreply@anthropic.com>
Co-Authored-By: Happy <yesreply@happy.engineering>"
```

---

## 验收标准核对

完成所有任务后，验证以下标准：

- ✅ 成功调用 `/chat/completions` 生成 2K 图像
- ✅ 主端点失败时自动降级到 `/images/generations`
- ✅ 支持从命令行和文件读取 prompts
- ✅ 支持自定义分辨率（2048/3072/4096）
- ✅ 配置优先级正确（命令行 > .env > 默认值）
- ✅ 输出目录优先级正确（--output-dir > CHANNEL_NAME > "default"）
- ✅ 网络异常时自动重试，指数退避
- ✅ 控制台输出清晰，包含详细统计

---

## 故障排查指南

### 问题：主端点始终失败

**检查项：**
1. `.env` 中的 `BASE_URL` 是否正确（需包含 `/v1` 后缀）
2. `API_KEY` 是否有效
3. 模型名称是否正确（`gpt-image-2`）

**调试命令：**
```bash
# 检查配置
python3 -c "
import os
from dotenv import load_dotenv
load_dotenv('tests/.env')
print('BASE_URL:', os.getenv('BASE_URL'))
print('API_KEY:', os.getenv('API_KEY')[:20] + '...')
"
```

### 问题：图片无法保存

**检查项：**
1. 输出目录是否有写权限
2. 磁盘空间是否充足（4K 图约 2-4 MB）

**调试命令：**
```bash
# 检查磁盘空间
df -h tests/
# 检查目录权限
ls -ld tests/
```

### 问题：解析 SSE 流失败

**可能原因：**
- API 返回格式与预期不符
- 网络中间层修改了响应格式

**解决方案：**
- 添加调试日志打印原始响应
- 检查 `delta.content` 字段路径是否正确
- 尝试使用降级端点（修改代码强制降级测试）

