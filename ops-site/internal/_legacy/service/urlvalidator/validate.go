package urlvalidator

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

var (
	ErrEmpty      = errors.New("url is empty")
	ErrBadScheme  = errors.New("url scheme must be http or https")
	ErrEmptyHost  = errors.New("url host is empty")
	ErrParseError = errors.New("url parse error")
	ErrPrivateIP  = errors.New("url resolves to private/loopback/link-local/metadata IP")
	ErrDNSResolve = errors.New("url DNS lookup failed")
)

// Mode 控制 SSRF 严格度。
//
// prod: 拒绝 loopback / 私网 / link-local / multicast / unspecified / 元数据 IP
// dev:  仅拒绝云元数据 IP（169.254.169.254 / fd00:ec2::254），允许 loopback / 私网，
//
//	方便研发用 192.168.* 内网域名做远程联调（与 ops-site CLAUDE.md 铁律 #9 同源）。
type Mode int

const (
	ModeDev Mode = iota
	ModeProd
)

// resolver 抽象出来便于测试时替换；零值即标准 DNS 解析。
type resolver interface {
	LookupIP(ctx context.Context, network, host string) ([]net.IP, error)
}

var defaultResolver resolver = net.DefaultResolver

// Validate 校验 URL，按 mode 决定 SSRF 严格度。
//
// 校验顺序：
//  1. 非空 / 可解析
//  2. scheme ∈ {http, https}
//  3. host 非空
//  4. host 是 IP 形态：直接判私网/loopback/...（按 mode）
//  5. host 是域名：DNS 解析后逐 IP 校验（按 mode）
func Validate(ctx context.Context, raw string, mode Mode) error {
	if strings.TrimSpace(raw) == "" {
		return ErrEmpty
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ErrParseError
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ErrBadScheme
	}
	host := u.Hostname()
	if host == "" {
		return ErrEmptyHost
	}

	if ip := net.ParseIP(host); ip != nil {
		if blocked, reason := blockIP(ip, mode); blocked {
			return fmt.Errorf("%w: %s (%s)", ErrPrivateIP, ip.String(), reason)
		}
		return nil
	}

	// dev 模式跳过域名 DNS 校验：研发联调可能用任意 hosts 文件指向，且 dev 也允许私网。
	// prod 模式必走 DNS：阻断 DNS rebinding（域名 -> 内网 IP）。
	if mode == ModeDev {
		return nil
	}

	ips, err := defaultResolver.LookupIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDNSResolve, err)
	}
	if len(ips) == 0 {
		return fmt.Errorf("%w: no addresses for %s", ErrDNSResolve, host)
	}
	for _, ip := range ips {
		if blocked, reason := blockIP(ip, mode); blocked {
			return fmt.Errorf("%w: %s -> %s (%s)", ErrPrivateIP, host, ip.String(), reason)
		}
	}
	return nil
}

// SafeRedirectChecker 返回适用于 http.Client.CheckRedirect 的回调。
// 重定向目标 URL 会再过一次 Validate；最多允许 10 跳。
func SafeRedirectChecker(mode Mode) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects (>10)")
		}
		return Validate(req.Context(), req.URL.String(), mode)
	}
}

func blockIP(ip net.IP, mode Mode) (bool, string) {
	if isMetadataIP(ip) {
		return true, "cloud metadata"
	}
	if mode == ModeDev {
		return false, ""
	}
	switch {
	case ip.IsLoopback():
		return true, "loopback"
	case ip.IsLinkLocalUnicast():
		return true, "link-local"
	case ip.IsMulticast():
		return true, "multicast"
	case ip.IsUnspecified():
		return true, "unspecified"
	case isPrivateIP(ip):
		return true, "private (RFC1918/RFC4193)"
	}
	return false, ""
}

// isMetadataIP 判云元数据 IP（dev 也拒）。
//   - AWS / Azure / GCP / Aliyun 都用 IPv4 169.254.169.254
//   - AWS IMDSv6 在 fd00:ec2::254
func isMetadataIP(ip net.IP) bool {
	if v4 := ip.To4(); v4 != nil {
		return v4[0] == 169 && v4[1] == 254 && v4[2] == 169 && v4[3] == 254
	}
	awsImdsV6 := net.ParseIP("fd00:ec2::254")
	return ip.Equal(awsImdsV6)
}

func isPrivateIP(ip net.IP) bool {
	for _, cidr := range privateCIDRs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

var privateCIDRs = func() []*net.IPNet {
	blocks := []string{
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"169.254.0.0/16",
		"127.0.0.0/8",
		"0.0.0.0/8",
		"224.0.0.0/4",
		"::1/128",
		"fc00::/7",
		"fe80::/10",
		"ff00::/8",
	}
	out := make([]*net.IPNet, 0, len(blocks))
	for _, b := range blocks {
		_, n, err := net.ParseCIDR(b)
		if err == nil {
			out = append(out, n)
		}
	}
	return out
}()
