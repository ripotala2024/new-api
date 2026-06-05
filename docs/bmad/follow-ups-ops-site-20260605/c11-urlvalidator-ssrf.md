---
id: ops-site-followup-c11-ssrf
priority: P0
epic: 6 (portal)
status: done
closed: 2026-06-05
closed_by: Claude (worktree fix-ops-site-followups-20260605)
opened: 2026-06-05
opened_by: Claude × Codex review
related_finding: docs/superpowers/reviews/2026-06-05-ops-site-full-review.md#C11
---

# C11 — urlvalidator SSRF 防护缺失

## 风险摘要

`ops-site/internal/service/urlvalidator/validate.go` 的 URL 校验只检查 scheme=http/https + host 非空，**接受指向内网 / 元数据服务的 URL**：

- `http://127.0.0.1:6379/` → Redis 直连
- `http://169.254.169.254/latest/meta-data/` → 云服务商元数据（AWS/Azure/GCP）
- `http://192.168.1.1/admin` → 路由器后台
- `http://10.0.0.1/` → RFC1918 私网

## 当前影响 vs 未来影响

- **现在**：portal_link 仅存储不主动请求；攻击面有限于"管理员配置的链接被打开访问"，但点击恶意链接仍可能在用户浏览器侧触发（视 portal 是否做 iframe 嵌入而定）
- **未来**：任何加预览图抓取、站点健康检查、favicon 抓取的功能立即被利用做 SSRF

## 修复方案

```go
// 1. 解析 IP（直连 IP 形态的 URL）
host := u.Hostname()
if ip := net.ParseIP(host); ip != nil {
    if isPrivate(ip) || ip.IsLoopback() || ip.IsLinkLocalUnicast() ||
       ip.IsMulticast() || ip.IsUnspecified() || isMetadata(ip) {
        return ErrPrivateIP
    }
}

// 2. DNS 解析（域名形态的 URL）
ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
if err != nil { return ErrDNSResolve }
for _, ip := range ips {
    if isPrivate(ip) || ip.IsLoopback() ||
       ip.IsLinkLocalUnicast() || ip.IsMulticast() || isMetadata(ip) {
        return ErrPrivateIP
    }
}

// 3. HTTP client 禁止或校验重定向后的目标 IP
client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
    return validateURL(req.URL)  // 重新跑一次同样的校验
}
```

被拒 IP 段：
- `127.0.0.0/8` (loopback)
- `::1/128` (loopback IPv6)
- `10.0.0.0/8` (RFC1918)
- `172.16.0.0/12` (RFC1918)
- `192.168.0.0/16` (RFC1918)
- `169.254.0.0/16` (link-local IPv4) — **特别拒云元数据 169.254.169.254**
- `fe80::/10` (link-local IPv6)
- `fc00::/7` (RFC4193 unique local IPv6)
- 224.0.0.0/4 (multicast)
- 0.0.0.0/8 (unspecified)

## 验收

1. 单元测试覆盖以上 9 个 IP 段，每段至少 1 例
2. 测试 DNS 重解析：构造测试 resolver 返回 127.0.0.1 时 Validate 拒绝
3. 测试重定向：mock HTTP server 返回 302 → http://127.0.0.1:6379，client 应拒绝
4. 现有 portal_link 数据迁移：扫一遍 db，把违反新规则的记录标记为 `enabled=false` + 记入 audit

## 工作量估算

~1 人日（核心 + 测试 + 数据迁移）

## 双模型置信度

Claude 10/10 + Codex 10/10
