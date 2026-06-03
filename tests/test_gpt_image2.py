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

# 加载 tests/.env 配置
load_dotenv(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".env"))

# 常量
RETRY_BACKOFF = 5  # 首次重试等待秒数
TIMEOUT = (10, 300)  # 连接超时 10s，读取超时 300s


def _is_retryable(status_code: int) -> bool:
    """判断 HTTP 状态码是否值得重试（5xx / 429 / 408）"""
    return status_code >= 500 or status_code in (429, 408)


def _extract_base64_images(content: str) -> List[str]:
    """从 markdown 内容中提取 base64 图片 data URL"""
    pattern = r"!\[.*?\]\((data:image/[^;]+;base64,[A-Za-z0-9+/=]+)\)"
    return re.findall(pattern, content)


def _should_fallback(status_code: int, response_text: str) -> bool:
    """判断是否应该降级到 /images/generations"""
    if status_code in (400, 404):
        return True

    fallback_keywords = ["not supported", "invalid endpoint", "unknown endpoint"]
    return any(keyword in response_text.lower() for keyword in fallback_keywords)


def load_config(args: argparse.Namespace) -> dict:
    """
    合并 .env 和命令行参数，返回最终配置字典
    优先级：命令行参数 > .env > 硬编码默认值
    """
    # 必填项（优先使用 GPT_IMAGE2_ 前缀，回退到通用变量）
    api_key = os.getenv("GPT_IMAGE2_API_KEY") or os.getenv("API_KEY")
    base_url = os.getenv("GPT_IMAGE2_BASE_URL") or os.getenv("BASE_URL")

    if not api_key or not base_url:
        raise ValueError("错误: 请在 tests/.env 中配置 GPT_IMAGE2_API_KEY 和 GPT_IMAGE2_BASE_URL（或通用的 API_KEY 和 BASE_URL）")

    # 可选项（命令行 > GPT_IMAGE2_前缀 > 通用变量 > 默认值）
    model = args.model or os.getenv("GPT_IMAGE2_MODEL") or os.getenv("MODEL", "gpt-image-2")
    size = args.size or int(os.getenv("GPT_IMAGE2_SIZE") or os.getenv("IMAGE_SIZE", "2048"))
    quality = args.quality or os.getenv("GPT_IMAGE2_QUALITY") or os.getenv("IMAGE_QUALITY", "high")
    max_retries = args.max_retries if args.max_retries is not None else int(os.getenv("GPT_IMAGE2_MAX_RETRIES") or os.getenv("MAX_RETRIES", "3"))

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


if __name__ == "__main__":
    main()
