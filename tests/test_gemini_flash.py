"""
测试脚本：通过 OpenAI 兼容协议调用 gemini-3.1-flash-image-preview 生成图像
必须使用 stream=True，非流式模式下图像生成请求不返回
"""

import base64
import json
import os
import re
import requests

API_KEY = "sk-xxx"
BASE_URL = "https://zyapi.xmsxb.com/v1"
OUTPUT_DIR = os.path.dirname(os.path.abspath(__file__))


def test_image_generation():
    print("=== 图像生成测试 ===")
    print("正在请求 API（流式模式）...")

    resp = requests.post(
        f"{BASE_URL}/chat/completions",
        headers={
            "Content-Type": "application/json",
            "Authorization": f"Bearer {API_KEY}",
        },
        json={
            "model": "gemini-3.1-flash-image-preview",
            "messages": [
                {"role": "user", "content": "请画一只在樱花树下打盹的橘猫，水彩风格。"}
            ],
            "response_modalities": ["image", "text"],
            "stream": True,
        },
        stream=True,
        timeout=(10, 300),
    )

    print(f"状态码: {resp.status_code}")
    if resp.status_code != 200:
        print(f"错误: {resp.text[:500]}")
        return

    # 从 SSE 流中拼接完整内容
    content = ""
    model = ""
    for line in resp.iter_lines(decode_unicode=True):
        if not line or not line.startswith("data: "):
            continue
        data_str = line[6:]
        if data_str == "[DONE]":
            break
        chunk = json.loads(data_str)
        if not model and chunk.get("model"):
            model = chunk["model"]
        choices = chunk.get("choices", [])
        if not choices:
            continue
        delta = choices[0].get("delta", {})
        if delta.get("content"):
            content += delta["content"]

    print(f"模型: {model}")
    print(f"响应内容长度: {len(content)} 字符")

    # 提取 markdown 内嵌的 base64 图片
    images = re.findall(r"data:image/[^;]+;base64,[A-Za-z0-9+/=]+", content)
    if images:
        for i, data_url in enumerate(images):
            _, b64data = data_url.split(",", 1)
            img_bytes = base64.b64decode(b64data)
            filepath = os.path.join(OUTPUT_DIR, f"output_{i}.jpg")
            with open(filepath, "wb") as f:
                f.write(img_bytes)
            print(f"图片已保存: {filepath} ({len(img_bytes)} bytes)")
        text = re.sub(r"!\[.*?\]\(data:image/[^)]+\)", "", content).strip()
        if text:
            print(f"文本: {text}")
    else:
        print(f"回复: {content[:500]}")


if __name__ == "__main__":
    test_image_generation()
    print("测试完成。")
