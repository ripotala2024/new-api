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
