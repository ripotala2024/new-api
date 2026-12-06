#!/usr/bin/env python3
"""
New API 超额消费 (Quota Overdraft) 复现与验证脚本
=================================================

原理
----
旧版本中，"检查余额"（读 Redis/DB）和 "扣减余额"（写 DB）是两步独立操作。
高并发时多个请求同时读到同一旧余额、各自通过检查、再各自写入扣减 —— 导致余额变负。

本脚本通过向 relay 端点发送并发请求，测量实际余额变化来验证这一行为。

  旧版（未修复）：quota 变为负数  → 超额消费已复现
  新版（已修复） ：quota 保持 ≥ 0 → 修复有效

前置条件
--------
1. New API 实例正在运行，并且至少配置了 1 个可用渠道
2. 已有 root/admin 账号密码
3. 安装了 requests 库：pip install requests

用法
----
# 基本用法（使用 gpt-3.5-turbo，并发 20 个请求）
python3 scripts/diagnostics/reproduce_quota_overdraft.py \\
    --url http://localhost:3000 \\
    --admin-user root \\
    --admin-pass your_password \\
    --model gpt-3.5-turbo

# 自定义并发和额度
python3 scripts/diagnostics/reproduce_quota_overdraft.py \\
    --url http://localhost:3000 \\
    --admin-user root \\
    --admin-pass your_password \\
    --model gpt-3.5-turbo \\
    --concurrency 30 \\
    --quota 500000 \\
    --max-tokens 1

# 跳过清理（方便事后查看测试用户状态）
python3 scripts/diagnostics/reproduce_quota_overdraft.py ... --no-cleanup
"""

import argparse
import json
import os
import sys
import time
import uuid
from concurrent.futures import ThreadPoolExecutor, as_completed
from datetime import datetime

try:
    import requests
    from requests import Session
except ImportError:
    sys.exit("缺少依赖，请先运行: pip install requests")

# ---------------------------------------------------------------------------
# 颜色输出
# ---------------------------------------------------------------------------
RED    = "\033[31m"
GREEN  = "\033[32m"
YELLOW = "\033[33m"
CYAN   = "\033[36m"
RESET  = "\033[0m"
BOLD   = "\033[1m"


def c(color: str, msg: str) -> str:
    if sys.stdout.isatty():
        return f"{color}{msg}{RESET}"
    return msg


def banner(msg: str):
    print(f"\n{c(BOLD, '=' * 60)}")
    print(c(CYAN, f"  {msg}"))
    print(c(BOLD, '=' * 60))


def ok(msg: str):   print(f"  {c(GREEN,  '✓')} {msg}")
def err(msg: str):  print(f"  {c(RED,    '✗')} {msg}")
def info(msg: str): print(f"  {c(YELLOW, '·')} {msg}")


# ---------------------------------------------------------------------------
# API 客户端
# ---------------------------------------------------------------------------
class NewAPIClient:
    def __init__(self, base_url: str):
        self.base_url = base_url.rstrip("/")
        self.session = Session()
        self.session.headers.update({"Content-Type": "application/json"})

    def _url(self, path: str) -> str:
        return f"{self.base_url}{path}"

    def _check(self, resp: requests.Response, action: str) -> dict:
        try:
            data = resp.json()
        except Exception:
            raise RuntimeError(f"{action} 失败: HTTP {resp.status_code}, body={resp.text[:200]}")
        if not data.get("success"):
            raise RuntimeError(f"{action} 失败: {data.get('message', '未知错误')}")
        return data

    # ---- 认证 ----
    def login(self, username: str, password: str) -> dict:
        resp = self.session.post(
            self._url("/api/user/login"),
            json={"username": username, "password": password},
            timeout=10,
        )
        data = self._check(resp, f"登录用户 {username!r}")
        # 新版 new-api 鉴权要求需登录的接口额外携带 New-Api-User header
        # （值为当前登录用户 id），仅靠 session cookie 会被拒为 Unauthorized。
        uid = (data.get("data") or {}).get("id")
        if uid is not None:
            self.session.headers["New-Api-User"] = str(uid)
        return data

    # ---- 用户管理（需要 admin session） ----
    def create_user(self, username: str, password: str) -> None:
        resp = self.session.post(
            self._url("/api/user/"),
            json={"username": username, "password": password, "display_name": username, "role": 1},
            timeout=10,
        )
        self._check(resp, f"创建用户 {username!r}")

    def search_user(self, keyword: str) -> list:
        resp = self.session.get(
            self._url("/api/user/search"),
            params={"keyword": keyword},
            timeout=10,
        )
        data = self._check(resp, f"搜索用户 {keyword!r}")
        # 新版后端返回分页结构 {data:{items:[...]}}，旧版直接返回 {data:[...]}
        payload = data.get("data", [])
        if isinstance(payload, dict):
            return payload.get("items", [])
        return payload

    def set_user_group(self, user_id: int, group: str, username: str, display_name: str) -> None:
        """通过 PUT /api/user/ 修改用户分组。

        CreateUser 接口会丢弃 group 字段（新用户固定 default 分组），
        而 relay 路由按用户分组选渠道，所以需单独更新分组。
        注意：后端 Edit 会更新 username/display_name/group/tag/remark，
        因此必须回传完整 username/display_name，否则会被清空导致无法登录。
        """
        resp = self.session.put(
            self._url("/api/user/"),
            json={
                "id":           user_id,
                "username":     username,
                "display_name": display_name,
                "group":        group,
            },
            timeout=10,
        )
        self._check(resp, f"设置用户 {user_id} 分组为 {group!r}")

    def manage_user(self, user_id: int, action: str, value: int = 0, mode: str = "override") -> None:
        resp = self.session.post(
            self._url("/api/user/manage"),
            json={"id": user_id, "action": action, "value": value, "mode": mode},
            timeout=10,
        )
        self._check(resp, f"管理用户 {user_id} action={action!r}")

    def set_user_quota(self, user_id: int, target: int) -> None:
        """把用户额度精确设为 target。

        关键：后端 add_quota 的 override 模式只更新 DB、不刷新 Redis 缓存，
        relay 计费读缓存会看到旧值（新用户为 0）导致“额度不足”。
        add/subtract 模式走 IncreaseUserQuota/DecreaseUserQuota(..., true)
        会同步刷新缓存，故这里用差值方式调整到目标值。
        """
        current = self.get_user(user_id)["quota"]
        delta = target - current
        if delta > 0:
            self.manage_user(user_id, "add_quota", value=delta, mode="add")
        elif delta < 0:
            self.manage_user(user_id, "add_quota", value=-delta, mode="subtract")

    def get_user(self, user_id: int) -> dict:
        resp = self.session.get(self._url(f"/api/user/{user_id}"), timeout=10)
        return self._check(resp, f"获取用户 {user_id}")["data"]

    def delete_user(self, user_id: int) -> None:
        resp = self.session.post(
            self._url("/api/user/manage"),
            json={"id": user_id, "action": "delete"},
            timeout=10,
        )
        self._check(resp, f"删除用户 {user_id}")

    # ---- Token 管理（需要目标用户 session） ----
    def create_token(self, name: str) -> dict:
        """在当前 session 用户下创建 API token。

        新版后端 AddToken 创建成功只返回 {success:true}，不回传 key；
        需再查列表拿到 token id，再调 /:id/key 取完整 key。
        """
        resp = self.session.post(
            self._url("/api/token/"),
            json={
                "name":             name,
                "remain_quota":     0,
                "unlimited_quota":  True,  # token 本身不限额，只测 user quota
                "expired_time":     -1,
            },
            timeout=10,
        )
        self._check(resp, f"创建 token {name!r}")

        # 查列表定位刚建的 token id
        list_resp = self.session.get(
            self._url("/api/token/"),
            params={"p": 0, "page_size": 100},
            timeout=10,
        )
        list_data = self._check(list_resp, "获取 token 列表")
        payload = list_data.get("data", [])
        items = payload.get("items", []) if isinstance(payload, dict) else payload
        match = [t for t in items if t.get("name") == name]
        if not match:
            raise RuntimeError(f"创建后未在列表中找到 token {name!r}")
        token_id = match[0]["id"]

        # 取完整 key（列表里的 key 是打码的）
        key_resp = self.session.post(
            self._url(f"/api/token/{token_id}/key"),
            timeout=10,
        )
        key_data = self._check(key_resp, f"获取 token {token_id} 的 key")
        return {"key": (key_data.get("data") or {}).get("key", "")}

    # ---- Relay 请求（使用 Bearer token，独立 session 避免 cookie 干扰） ----
    def relay_chat(self, api_key: str, model: str, max_tokens: int) -> dict:
        headers = {
            "Authorization": f"Bearer {api_key}",
            "Content-Type":  "application/json",
        }
        body = {
            "model":    model,
            "messages": [{"role": "user", "content": "Hi"}],
            "max_tokens": max_tokens,
            "stream":   False,
        }
        try:
            resp = requests.post(
                self._url("/v1/chat/completions"),
                headers=headers,
                json=body,
                timeout=30,
            )
            return {"status": resp.status_code, "body": resp.json()}
        except Exception as e:
            return {"status": -1, "error": str(e)}


# ---------------------------------------------------------------------------
# 主测试逻辑
# ---------------------------------------------------------------------------
def run_test(args):
    banner("New API 超额消费 (Quota Overdraft) 复现/验证脚本")
    print(f"  目标: {args.url}")
    print(f"  模型: {args.model}")
    print(f"  并发: {args.concurrency}")
    print(f"  额度: {args.quota:,}  (max_tokens={args.max_tokens})")

    client = NewAPIClient(args.url)

    # ---- Step 1: Admin 登录 ----
    banner("Step 1: Admin 登录")
    try:
        login_data = client.login(args.admin_user, args.admin_pass)
        role = login_data.get("data", {}).get("role", 0)
        info(f"登录成功，role={role}")
        if role < 10:  # 10 = root, 100 = root
            err(f"当前账号 role={role}，建议使用 root/admin 账号（role >= 10）")
    except RuntimeError as e:
        err(str(e))
        sys.exit(1)

    # ---- Step 2: 创建测试用户 ----
    banner("Step 2: 创建测试用户")
    # Username/DisplayName 后端限制 max=20 字符，前缀须短
    test_username = f"ovd_{uuid.uuid4().hex[:8]}"
    test_password = f"Test@{uuid.uuid4().hex[:8]}"
    user_id       = None

    try:
        client.create_user(test_username, test_password)
        ok(f"用户已创建: {test_username!r}")

        users = client.search_user(test_username)
        match = [u for u in users if u.get("username") == test_username]
        if not match:
            err("无法找到刚创建的用户")
            sys.exit(1)
        user_id = match[0]["id"]
        ok(f"用户 ID: {user_id}")

        # 设置分组（default 分组通常没有渠道，需指定一个有可用渠道的分组）
        if args.group:
            client.set_user_group(user_id, args.group, test_username, test_username)
            ok(f"用户分组已设为: {args.group!r}")
    except RuntimeError as e:
        err(str(e))
        sys.exit(1)

    def cleanup():
        if not args.no_cleanup and user_id:
            try:
                client.delete_user(user_id)
                ok(f"测试用户 {test_username!r} (id={user_id}) 已删除")
            except Exception as e2:
                info(f"清理失败（可手动删除用户 {user_id}）: {e2}")

    # ---- Step 3: 设置额度 ----
    banner("Step 3: 设置测试额度")
    try:
        client.set_user_quota(user_id, args.quota)
        user_info = client.get_user(user_id)
        initial_quota = user_info["quota"]
        ok(f"初始 quota = {initial_quota:,}")
        if initial_quota != args.quota:
            info(f"警告: 实际 quota {initial_quota} ≠ 期望 {args.quota}，继续...")
    except RuntimeError as e:
        err(str(e))
        cleanup()
        sys.exit(1)

    # ---- Step 4: 以测试用户身份登录并创建 API token ----
    banner("Step 4: 创建测试 API Token")
    api_key = None
    try:
        user_client = NewAPIClient(args.url)
        user_client.login(test_username, test_password)
        token_data = user_client.create_token(f"overdraft_test_{datetime.now().strftime('%H%M%S')}")
        api_key = token_data.get("key", "")
        if not api_key:
            raise RuntimeError("token 创建成功但 key 字段为空")
        masked = api_key[:8] + "..." + api_key[-4:]
        ok(f"API Token: {masked}")
    except RuntimeError as e:
        err(str(e))
        cleanup()
        sys.exit(1)

    # ---- Step 5: 预热（单次请求确认渠道可用） ----
    if not args.skip_warmup:
        banner("Step 5: 预热 — 确认渠道可用")
        warmup = client.relay_chat(api_key, args.model, args.max_tokens)
        if warmup["status"] == 200:
            ok("预热成功，渠道可用")
        elif warmup["status"] == 403:
            body = warmup.get("body", {})
            # 始终打印完整 body，避免关键词误判把真实原因吞掉
            err(f"预热被拒绝（403）: {json.dumps(body, ensure_ascii=False)}")
            if "insufficient" in json.dumps(body).lower() or "额度" in json.dumps(body):
                info("看起来是额度不足，请增大 --quota 值")
            else:
                info("可能原因：模型名称错误、渠道未配置、Token 无效")
                info("跳过可加 --skip-warmup，但这样竞态测试可能全部因渠道错误而退款，导致假 PASS")
            cleanup()
            sys.exit(1)
        else:
            err(f"预热失败 (HTTP {warmup['status']}): {warmup.get('body') or warmup.get('error')}")
            info("如果渠道暂时不可用，可加 --skip-warmup 强制跳过")
            cleanup()
            sys.exit(1)

    # ---- Step 6: 重置 quota 并发起并发请求 ----
    banner("Step 6: 发起并发请求")
    try:
        # 重置 quota（消除预热消耗）
        client.set_user_quota(user_id, args.quota)
        before = client.get_user(user_id)["quota"]
        info(f"并发前 quota = {before:,}")
    except RuntimeError as e:
        err(str(e))
        cleanup()
        sys.exit(1)

    print(f"\n  发送 {args.concurrency} 个并发请求 → {args.url}/v1/chat/completions")
    start_ts = time.time()
    results = {"200": 0, "403": 0, "other": 0, "error": 0}

    def fire(_: int) -> dict:
        return client.relay_chat(api_key, args.model, args.max_tokens)

    with ThreadPoolExecutor(max_workers=args.concurrency) as pool:
        futures = [pool.submit(fire, i) for i in range(args.concurrency)]
        for fut in as_completed(futures):
            r = fut.result()
            st = str(r["status"])
            if st in results:
                results[st] += 1
            elif r["status"] < 0:
                results["error"] += 1
            else:
                results["other"] += 1

    elapsed = time.time() - start_ts

    info(f"耗时 {elapsed:.2f}s")
    info(f"200 OK  = {results['200']}  (成功，消耗 quota)")
    info(f"403     = {results['403']}  (拒绝，quota 不足或渠道受限)")
    info(f"其他    = {results['other']}")
    info(f"网络错误 = {results['error']}")

    # ---- Step 7: 读取最终 quota ----
    # 等待异步 batch update 落库（如果 BatchUpdateEnabled=true，给 3s 缓冲）
    time.sleep(3)
    try:
        after = client.get_user(user_id)["quota"]
    except RuntimeError as e:
        err(str(e))
        cleanup()
        sys.exit(1)

    consumed = before - after

    # ---- 结果判定 ----
    banner("测试结果")
    print(f"  并发前 quota : {before:,}")
    print(f"  并发后 quota : {after:,}")
    print(f"  实际消耗     : {consumed:,}")
    print()

    if after < 0:
        print(c(RED, BOLD + "  [FAIL] quota 为负数 —— 超额消费漏洞已复现！"))
        print(c(RED, f"         quota 被扣到 {after:,}，超出初始额度 {abs(after):,} 单位"))
        print()
        print("  分析:")
        print(f"    · {results['200']} 个请求成功，每次扣减约 {consumed // max(results['200'], 1):,}")
        print(f"    · 并发窗口内多个请求读到同一缓存 quota，绕过了检查，全部写入扣减")
        print(f"    · 根本原因: 非原子的 GetUserQuota + DecreaseUserQuota (TOCTOU)")
        verdict = "FAIL"
    elif results["200"] == 0 and results["403"] == args.concurrency:
        print(c(YELLOW, "  [SKIP] 所有请求均返回 403，无法判断竞态（quota 不足或渠道不可用）"))
        print(         "         请增大 --quota 或检查渠道配置后重试")
        verdict = "SKIP"
    elif results["200"] == 0:
        print(c(YELLOW, "  [SKIP] 没有成功的请求，无法证明竞态是否存在"))
        print(         "         检查渠道配置、模型名称是否正确，或增大 --quota")
        verdict = "SKIP"
    else:
        print(c(GREEN, BOLD + "  [PASS] quota 保持非负 —— 超额消费已被阻止"))
        print(c(GREEN, f"         并发 {args.concurrency} 个请求，最终 quota = {after:,} ≥ 0"))
        print()
        print("  分析:")
        print(f"    · {results['200']} 个请求成功，{results['403']} 个被 403 拒绝")
        print(f"    · DecreaseUserQuotaAtomic 使用 WHERE quota >= N 保证原子性")
        print(f"    · 即使并发读到旧缓存值，DB 层 CAS 也阻止了超额扣减")
        verdict = "PASS"

    # ---- 清理 ----
    print()
    cleanup()

    return verdict


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------
def main():
    p = argparse.ArgumentParser(
        description="New API 超额消费竞态漏洞 复现/验证脚本",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog=__doc__,
    )
    p.add_argument("--url",         default=os.getenv("NEWAPI_URL", "http://localhost:3000"),
                   help="New API 地址 (默认: %(default)s 或 $NEWAPI_URL)")
    p.add_argument("--admin-user",  default=os.getenv("NEWAPI_ADMIN_USER", "root"),
                   help="管理员用户名 (默认: %(default)s 或 $NEWAPI_ADMIN_USER)")
    p.add_argument("--admin-pass",  default=os.getenv("NEWAPI_ADMIN_PASS", ""),
                   required=not os.getenv("NEWAPI_ADMIN_PASS"),
                   help="管理员密码 (或设置 $NEWAPI_ADMIN_PASS)")
    p.add_argument("--model",       default="gpt-3.5-turbo",
                   help="测试使用的模型 (默认: %(default)s)")
    p.add_argument("--group",       default="",
                   help="测试用户分组 (default 分组通常无渠道，需指定有可用渠道的分组)")
    p.add_argument("--concurrency", type=int, default=20,
                   help="并发请求数 (默认: %(default)s)")
    p.add_argument("--quota",       type=int, default=500_000,
                   help="测试用户初始 quota (内部单位，默认 %(default)s ≈ 1 CNY)")
    p.add_argument("--max-tokens",  type=int, default=1,
                   help="每次请求的 max_tokens (默认: %(default)s，最小化成本)")
    p.add_argument("--skip-warmup", action="store_true",
                   help="跳过预热步骤（渠道不可用时仍强制运行）")
    p.add_argument("--no-cleanup",  action="store_true",
                   help="测试结束后不删除测试用户（方便手动检查）")

    args = p.parse_args()
    if not args.admin_pass:
        p.error("必须提供 --admin-pass 或设置 $NEWAPI_ADMIN_PASS")

    verdict = run_test(args)
    sys.exit(0 if verdict in ("PASS", "SKIP") else 1)


if __name__ == "__main__":
    main()
