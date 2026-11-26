#!/usr/bin/env python3
"""测试 Claude (Anthropic /v1/messages) 协议聊天接口的延时情况。

输入 url 和 sk，发送 claude 协议聊天请求，统计：
- TTFT（首字节/首 token 延时，仅流式）
- 总耗时
- 多次请求的 min/avg/p50/p95/max 统计

仅使用 Python 标准库。
"""

from __future__ import annotations

import argparse
import json
import os
import random
import sys
import time
import urllib.error
import urllib.request


# 随机提示词池：模拟真实用户的多样化请求场景（问答、闲聊、翻译、总结、代码等）。
PROMPT_POOL = [
    "用一句话解释什么是量子纠缠。",
    "帮我写一首关于夏天雨后的短诗。",
    "把这句话翻译成英文：今天天气很好，适合出去散步。",
    "推荐三本适合入门机器学习的书。",
    "用 Python 写一个判断素数的函数。",
    "简单介绍一下明朝的历史背景。",
    "如何用一周时间养成早起的习惯？给点建议。",
    "解释一下 HTTP 和 HTTPS 的区别。",
    "给我讲一个简短的冷笑话。",
    "总结一下番茄工作法的核心要点。",
    "红烧肉的家常做法是什么？",
    "为什么天空在白天是蓝色的？",
    "帮我起三个科技创业公司的名字。",
    "什么是复利？用生活中的例子说明。",
    "列举五个提高工作效率的小技巧。",
]


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="测试 Claude /v1/messages 协议聊天接口的延时。"
    )
    parser.add_argument(
        "--url",
        default=os.getenv("CLAUDE_BASE_URL", "https://api.lingmiaoai.com"),
        help="API base URL（自动补 /v1/messages），或直接给完整 messages 地址。",
    )
    parser.add_argument(
        "--sk",
        "--api-key",
        dest="sk",
        default=os.getenv("CLAUDE_API_KEY"),
        help="API Key（sk-xxx），默认读环境变量 CLAUDE_API_KEY。",
    )
    parser.add_argument(
        "--model", default="claude-sonnet-4-6", help="模型名，默认 claude-sonnet-4-6。"
    )
    parser.add_argument(
        "--prompt",
        default=None,
        help="固定用户消息内容；不传则每次请求从内置提示词池随机选取，模拟真实场景。",
    )
    parser.add_argument(
        "--seed",
        type=int,
        default=None,
        help="随机种子，用于复现随机提示词序列（默认不固定）。",
    )
    parser.add_argument(
        "--system", default="你是一个有用的助手", help="system 提示词。"
    )
    parser.add_argument(
        "--max-tokens", type=int, default=1024, help="max_tokens，默认 1024。"
    )
    parser.add_argument(
        "--stream",
        action="store_true",
        help="使用流式请求并测 TTFT（首 token 延时）。",
    )
    parser.add_argument(
        "-n", "--runs", type=int, default=1, help="请求次数，默认 1。"
    )
    parser.add_argument(
        "--interval", type=float, default=0.0, help="每次请求间隔秒数，默认 0。"
    )
    parser.add_argument(
        "--version", default="2023-06-01", help="anthropic-version 头，默认 2023-06-01。"
    )
    parser.add_argument(
        "--timeout", type=float, default=120, help="请求超时秒数，默认 120。"
    )
    parser.add_argument(
        "--verbose", action="store_true", help="打印每次返回的文本内容。"
    )
    return parser.parse_args()


def messages_url(url: str) -> str:
    url = url.rstrip("/")
    if url.endswith("/messages"):
        return url
    if url.endswith("/v1"):
        return url + "/messages"
    return url + "/v1/messages"


def build_request(args: argparse.Namespace, prompt: str) -> urllib.request.Request:
    payload = {
        "model": args.model,
        "max_tokens": args.max_tokens,
        "system": args.system,
        "messages": [{"role": "user", "content": prompt}],
        "stream": args.stream,
    }
    body = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    return urllib.request.Request(
        messages_url(args.url),
        data=body,
        headers={
            "Content-Type": "application/json",
            "x-api-key": args.sk,
            "anthropic-version": args.version,
        },
        method="POST",
    )


def run_once(args: argparse.Namespace, prompt: str) -> dict:
    """执行单次请求，返回延时指标 dict。"""
    req = build_request(args, prompt)
    result = {
        "ttft": None,
        "total": None,
        "ok": False,
        "text": "",
        "error": None,
        "prompt": prompt,
    }

    start = time.perf_counter()
    try:
        with urllib.request.urlopen(req, timeout=args.timeout) as resp:
            status = getattr(resp, "status", 200)
            if status >= 400:
                result["error"] = f"HTTP {status}"
                return result

            if args.stream:
                first_seen = False
                texts = []
                for raw_line in resp:
                    line = raw_line.decode("utf-8", errors="replace").strip()
                    if not line.startswith("data:"):
                        continue
                    data = line[len("data:"):].strip()
                    if not data or data == "[DONE]":
                        continue
                    try:
                        event = json.loads(data)
                    except json.JSONDecodeError:
                        continue
                    if event.get("type") == "content_block_delta":
                        if not first_seen:
                            result["ttft"] = time.perf_counter() - start
                            first_seen = True
                        delta = event.get("delta") or {}
                        texts.append(delta.get("text", ""))
                result["text"] = "".join(texts)
            else:
                raw = resp.read().decode("utf-8", errors="replace")
                try:
                    data = json.loads(raw)
                    blocks = data.get("content") or []
                    result["text"] = "".join(
                        b.get("text", "") for b in blocks if isinstance(b, dict)
                    )
                except json.JSONDecodeError:
                    result["text"] = raw[:200]

            result["total"] = time.perf_counter() - start
            result["ok"] = True
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        result["error"] = f"HTTP {exc.code}: {body[:300]}"
    except urllib.error.URLError as exc:
        result["error"] = f"请求错误: {exc.reason}"
    except Exception as exc:  # noqa: BLE001
        result["error"] = f"{type(exc).__name__}: {exc}"
    return result


def percentile(values: list[float], pct: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    idx = int(round((pct / 100) * (len(ordered) - 1)))
    return ordered[idx]


def summarize(label: str, values: list[float]) -> None:
    if not values:
        return
    print(
        f"  {label:<6} min={min(values):.3f}s  avg={sum(values) / len(values):.3f}s  "
        f"p50={percentile(values, 50):.3f}s  p95={percentile(values, 95):.3f}s  "
        f"max={max(values):.3f}s  (n={len(values)})"
    )


def main() -> int:
    args = parse_args()
    if not args.sk:
        print("FAIL: 缺少 API Key，使用 --sk 或设置环境变量 CLAUDE_API_KEY。")
        return 2

    if args.seed is not None:
        random.seed(args.seed)

    prompt_mode = "固定" if args.prompt else f"随机池({len(PROMPT_POOL)})"
    print(f"目标: {messages_url(args.url)}")
    print(f"模型: {args.model}  流式: {args.stream}  次数: {args.runs}  提示词: {prompt_mode}")
    print("-" * 60)

    totals, ttfts = [], []
    fail_count = 0
    for i in range(1, args.runs + 1):
        prompt = args.prompt if args.prompt else random.choice(PROMPT_POOL)
        r = run_once(args, prompt)
        prompt_preview = prompt.replace("\n", " ")[:20]
        if not r["ok"]:
            fail_count += 1
            print(f"[{i}/{args.runs}] 失败: {r['error']}  «{prompt_preview}»")
        else:
            totals.append(r["total"])
            line = f"[{i}/{args.runs}] 总耗时={r['total']:.3f}s"
            if r["ttft"] is not None:
                ttfts.append(r["ttft"])
                line += f"  TTFT={r['ttft']:.3f}s"
            line += f"  «{prompt_preview}»"
            print(line)
            if args.verbose:
                preview = r["text"].replace("\n", " ")[:120]
                print(f"        回复: {preview}")
        if args.interval and i < args.runs:
            time.sleep(args.interval)

    print("-" * 60)
    if args.stream:
        summarize("TTFT", ttfts)
    summarize("总耗时", totals)
    if fail_count:
        print(f"失败 {fail_count}/{args.runs} 次。")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
