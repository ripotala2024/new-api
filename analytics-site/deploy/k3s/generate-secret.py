#!/usr/bin/env python3
"""生成新安装专用的私密 Kubernetes Secret 文件。不连接集群，不输出凭据。"""

import argparse
import base64
import json
import os
from pathlib import Path
import re
import secrets


def dns_label(value):
    if not re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", value):
        raise argparse.ArgumentTypeError("必须是 1–63 字符的 Kubernetes DNS label")
    return value


def secret(name, namespace, values):
    return {
        "apiVersion": "v1", "kind": "Secret",
        "metadata": {"name": name, "namespace": namespace},
        "type": "Opaque", "stringData": values,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", required=True, type=Path, help="私密输出文件；必须不存在，且放在 Git 仓库外")
    parser.add_argument("--namespace", default="newapi-master", type=dns_label)
    parser.add_argument("--secret-name", default="analytics-site-mirror", type=dns_label)
    parser.add_argument("--redis-secret", default="analytics-site-redis", type=dns_label)
    parser.add_argument("--redis-service", default="analytics-site-redis", type=dns_label)
    parser.add_argument("--redis-namespace", required=True, type=dns_label, help="数据环境独有的缓存命名空间")
    args = parser.parse_args()
    if args.secret_name == args.redis_secret:
        parser.error("分析站与 Redis 必须使用不同的 Secret")
    parent = args.output.parent.resolve(strict=True)
    if any((p / ".git").exists() for p in (parent, *parent.parents)):
        parser.error("请将实际 Secret 输出到 Git 仓库外")
    password = secrets.token_urlsafe(32)
    redis = secret(args.redis_secret, args.namespace, {"REDIS_PASSWORD": password})
    analytics = secret(args.secret_name, args.namespace, {
        "ANALYTICS_ADMIN_PASSWORD": secrets.token_urlsafe(32),
        "ANALYTICS_CONFIG_MASTER_KEY": base64.b64encode(secrets.token_bytes(32)).decode("ascii"),
        "ANALYTICS_REDIS_URL": f"redis://:{password}@{args.redis_service}.{args.namespace}.svc:6379/0",
        "ANALYTICS_REDIS_NAMESPACE": args.redis_namespace,
        "ANALYTICS_MIRROR_PG_DSN": "",  # 必须填写目标 DBA 签发的只读账号 DSN。
    })
    path = parent / args.output.name
    try:
        # 不覆盖文件或跟随同名符号链接，创建时即为 0600。
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except FileExistsError:
        parser.error("输出已存在，未覆盖。迁移/升级请保留原配置主密钥，不要重新生成。")
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        f.write("# 私密：新安装模板。请先填 ANALYTICS_MIRROR_PG_DSN；迁移原仓库须保留原主密钥。\n")
        f.write(json.dumps(analytics, indent=2) + "\n---\n" + json.dumps(redis, indent=2) + "\n")
    print(f"已生成私密 Secret 文件：{path}（未应用；PG 只读 DSN 待填）")


if __name__ == "__main__":
    main()
