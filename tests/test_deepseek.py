"""
测试脚本：通过 OpenAI 兼容协议调用 deepseek-v4-pro 思考模式（流式）
读取 tests/.env 中的 API_KEY 和 BASE_URL
"""

import os
from openai import OpenAI
from dotenv import load_dotenv

load_dotenv(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".env"))
API_KEY = os.getenv("API_KEY")
BASE_URL = os.getenv("BASE_URL")
MODEL = os.getenv("DEEPSEEK_MODEL", "deepseek-v4-pro")


def stream_chat(client, messages, turn):
    print(f"\n=== Turn {turn} ===")
    response = client.chat.completions.create(
        model=MODEL,
        messages=messages,
        stream=True,
        reasoning_effort="high",
        extra_body={"thinking": {"type": "enabled"}},
    )

    reasoning_content = ""
    content = ""
    reasoning_started = False
    content_started = False

    for chunk in response:
        if not chunk.choices:
            continue
        delta = chunk.choices[0].delta
        rc = getattr(delta, "reasoning_content", None)
        if rc:
            if not reasoning_started:
                print("\n--- reasoning ---")
                reasoning_started = True
            print(rc, end="", flush=True)
            reasoning_content += rc
        elif delta.content:
            if not content_started:
                print("\n--- content ---")
                content_started = True
            print(delta.content, end="", flush=True)
            content += delta.content

    print()
    return reasoning_content, content


def main():
    if not API_KEY or not BASE_URL:
        print("错误: 请在 tests/.env 中配置 API_KEY 和 BASE_URL")
        return

    client = OpenAI(api_key=API_KEY, base_url=BASE_URL)

    # Turn 1
    messages = [{"role": "user", "content": "9.11 and 9.8, which is greater?"}]
    reasoning_content, content = stream_chat(client, messages, 1)

    # Turn 2 — reasoning_content 会被 API 忽略，但保留以贴近示例
    messages.append({
        "role": "assistant",
        "reasoning_content": reasoning_content,
        "content": content,
    })
    messages.append({
        "role": "user",
        "content": "How many Rs are there in the word 'strawberry'?",
    })
    stream_chat(client, messages, 2)


if __name__ == "__main__":
    main()
