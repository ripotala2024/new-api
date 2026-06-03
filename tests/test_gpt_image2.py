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
