"""
测试脚本：通过 OpenAI 兼容协议调用 gpt-image-2 生成高分辨率图像
强制使用 /v1/images/generations 端点，对同一 prompt 依次生成 1K / 2K / 4K 三张图
读取 tests/.env 中的 API_KEY 和 BASE_URL
"""

import argparse
import base64
import json
import os
import time
from typing import List, Optional, Tuple

import requests
from dotenv import load_dotenv

# 加载 tests/.env 配置
load_dotenv(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".env"))

# 常量
RETRY_BACKOFF = 5  # 首次重试等待秒数
TIMEOUT = (10, 300)  # 连接超时 10s，读取超时 300s

# 固定生成的三档分辨率（正方形边长）
RESOLUTIONS: List[Tuple[str, int]] = [
    ("1K", 1024),
    ("2K", 2048),
    ("4K", 3840),  # 模型最长边上限 3840，即标准 4K UHD 宽边
]


def _is_retryable(status_code: int) -> bool:
    """判断 HTTP 状态码是否值得重试（5xx / 429 / 408）"""
    return status_code >= 500 or status_code in (429, 408)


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
    quality = args.quality or os.getenv("GPT_IMAGE2_QUALITY") or os.getenv("IMAGE_QUALITY", "high")
    max_retries = args.max_retries if args.max_retries is not None else int(os.getenv("GPT_IMAGE2_MAX_RETRIES") or os.getenv("MAX_RETRIES", "3"))

    # 输出目录（命令行 > CHANNEL_NAME > "default"）
    output_dir_name = args.output_dir or os.getenv("CHANNEL_NAME", "default")
    output_dir = os.path.join(os.path.dirname(os.path.abspath(__file__)), output_dir_name)

    return {
        "api_key": api_key,
        "base_url": base_url,
        "model": model,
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


def generate_via_images_api(
    prompt: str,
    size: int,
    config: dict
) -> Tuple[bool, Optional[List[bytes]], Optional[int]]:
    """
    通过 /v1/images/generations 生成图像（标准 JSON）
    返回: (成功标志, 图片字节数组列表 or None, 状态码 or None)
    """
    try:
        resp = requests.post(
            f"{config['base_url']}/v1/images/generations",
            headers={
                "Content-Type": "application/json",
                "Authorization": f"Bearer {config['api_key']}",
            },
            json={
                "model": config['model'],
                "prompt": prompt,
                "size": f"{size}x{size}",
                "quality": config['quality'],
                "n": 1,
                "response_format": "b64_json",
            },
            timeout=TIMEOUT,
        )

        if resp.status_code != 200:
            print(f"  HTTP {resp.status_code}: {resp.text[:200]}")
            return False, None, resp.status_code

        data = resp.json()
        items = data.get('data', [])
        if not items:
            print(f"  响应中无图片数据: {resp.text[:200]}")
            return False, None, resp.status_code

        # 兼容两种返回：b64_json（base64）或 url（远程图片，需下载）
        images_bytes = []
        for item in items:
            if item.get('b64_json'):
                images_bytes.append(base64.b64decode(item['b64_json']))
            elif item.get('url'):
                img_resp = requests.get(item['url'], timeout=TIMEOUT)
                img_resp.raise_for_status()
                images_bytes.append(img_resp.content)
            else:
                print(f"  图片项缺少 b64_json/url 字段: {json.dumps(item)[:200]}")

        if not images_bytes:
            return False, None, resp.status_code

        return True, images_bytes, resp.status_code

    except requests.RequestException as e:
        print(f"  请求异常: {e}")
        return False, None, None
    except (json.JSONDecodeError, KeyError) as e:
        print(f"  响应解析错误: {e} | 响应体: {resp.text[:200]}")
        return False, None, None


def save_images(
    image_bytes_list: List[bytes],
    index: int,
    res_label: str,
    output_dir: str
) -> int:
    """
    保存图片到文件，返回保存的文件数
    文件名格式：output_{索引:03d}_{分辨率档}[_{子索引}].jpg
    """
    os.makedirs(output_dir, exist_ok=True)

    saved_count = 0
    for i, img_bytes in enumerate(image_bytes_list):
        # 单图无子索引，多图添加子索引 _0, _1, _2...
        suffix = f"_{i}" if len(image_bytes_list) > 1 else ""
        filename = f"output_{index:03d}_{res_label}{suffix}.jpg"
        filepath = os.path.join(output_dir, filename)

        with open(filepath, "wb") as f:
            f.write(img_bytes)

        size_mb = len(img_bytes) / (1024 * 1024)
        print(f"  已保存: {filepath} ({size_mb:.1f} MB)")
        saved_count += 1

    return saved_count


def generate_one_resolution(
    prompt: str,
    index: int,
    res_label: str,
    size: int,
    config: dict
) -> int:
    """
    在单一分辨率下生成图片，带自动重试
    返回: 保存的图片数量
    """
    print(f"  [{res_label} {size}x{size}] 生成中...")

    last_status_code = None

    for attempt in range(1, config['max_retries'] + 1):
        if attempt > 1:
            wait = RETRY_BACKOFF * (2 ** (attempt - 2))
            print(f"    第 {attempt}/{config['max_retries']} 次重试，等待 {wait}s...")
            time.sleep(wait)

        success, images, status_code = generate_via_images_api(prompt, size, config)
        last_status_code = status_code

        if success and images:
            return save_images(images, index, res_label, config['output_dir'])

        # 失败且不可重试，直接退出
        if status_code and not _is_retryable(status_code):
            break

    print(f"  ❌ {res_label} 失败: 重试次数用尽")
    return 0


def generate_image(
    prompt: str,
    index: int,
    total: int,
    config: dict
) -> int:
    """
    对单个 prompt 依次生成 1K / 2K / 4K 三档分辨率
    返回: 成功保存的图片数量
    """
    print(f"\n[{index}/{total}] {prompt}")

    saved = 0
    for res_label, size in RESOLUTIONS:
        saved += generate_one_resolution(prompt, index, res_label, size, config)

    return saved


def main():
    """解析参数 → 加载配置 → 循环生成 → 输出统计"""
    parser = argparse.ArgumentParser(
        description="GPT Image 2 高分辨率图像生成测试（/v1/images/generations，1K/2K/4K）"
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
    res_desc = " / ".join(f"{label}({size}x{size})" for label, size in RESOLUTIONS)
    print(f"=== GPT Image 2 生成测试 ===")
    print(f"API: {config['base_url']}/v1/images/generations")
    print(f"模型: {config['model']}")
    print(f"分辨率: {res_desc}")
    print(f"质量: {config['quality']}")
    print(f"共 {total} 条提示词，每条生成 {len(RESOLUTIONS)} 张图，保存到 {config['output_dir']}")

    # 生成循环
    start_time = time.time()
    total_saved = 0

    for i, prompt in enumerate(prompts, 1):
        total_saved += generate_image(prompt, i, total, config)

    # 输出统计
    elapsed = time.time() - start_time
    expected = total * len(RESOLUTIONS)
    print(f"\n=== 测试完成 ===")
    print(f"成功保存: {total_saved} / 预期 {expected}")
    print(f"总耗时: {elapsed:.1f}s")


if __name__ == "__main__":
    main()
