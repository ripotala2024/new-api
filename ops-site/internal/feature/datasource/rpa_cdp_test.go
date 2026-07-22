package datasource

import "testing"

// TestRewriteWSHost 验证 CDP 返回的 ws 地址 host 被正确替换为 endpoint host。
// 这是经 k8s Service 访问的关键：CDP 恒返回 127.0.0.1，若不改写会拨回 ops-site 自身。
func TestRewriteWSHost(t *testing.T) {
	cases := []struct {
		name     string
		wsURL    string
		endpoint string
		want     string
	}{
		{
			name:     "service host 替换",
			wsURL:    "ws://127.0.0.1:9222/devtools/page/ABC123",
			endpoint: "http://browser-rpa:9222",
			want:     "ws://browser-rpa:9222/devtools/page/ABC123",
		},
		{
			name:     "endpoint 带尾斜杠",
			wsURL:    "ws://127.0.0.1:9222/devtools/page/XYZ",
			endpoint: "http://browser-rpa:9222/",
			want:     "ws://browser-rpa:9222/devtools/page/XYZ",
		},
		{
			name:     "localhost endpoint 保持可用",
			wsURL:    "ws://127.0.0.1:9222/devtools/page/AAA",
			endpoint: "http://127.0.0.1:9222",
			want:     "ws://127.0.0.1:9222/devtools/page/AAA",
		},
		{
			name:     "endpoint 不可解析则原样返回",
			wsURL:    "ws://127.0.0.1:9222/devtools/page/BBB",
			endpoint: "://bad",
			want:     "ws://127.0.0.1:9222/devtools/page/BBB",
		},
		{
			name:     "wsURL 不可解析则原样返回",
			wsURL:    "://bad-ws",
			endpoint: "http://browser-rpa:9222",
			want:     "://bad-ws",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := rewriteWSHost(c.wsURL, c.endpoint); got != c.want {
				t.Errorf("rewriteWSHost(%q, %q) = %q, 期望 %q", c.wsURL, c.endpoint, got, c.want)
			}
		})
	}
}

// TestNormalizeTabURL 验证 URL 规范化：去协议、去尾斜杠，供前缀匹配。
func TestNormalizeTabURL(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"https://claudecn.top/console", "claudecn.top/console"},
		{"http://app.cloubic.com/billing/", "app.cloubic.com/billing"},
		{"  https://platform.deepseek.com/usage  ", "platform.deepseek.com/usage"},
		{"https://x.com/", "x.com"},
	}
	for _, c := range cases {
		if got := normalizeTabURL(c.in); got != c.want {
			t.Errorf("normalizeTabURL(%q) = %q, 期望 %q", c.in, got, c.want)
		}
	}
}

// TestTabIDFromWSURL 验证从 CDP ws 调试地址末段取标签 id：openRPATab 关闭/复查临时
// 标签依赖它准确提取 id，取错会关错标签或找不到自己新建的标签。
func TestTabIDFromWSURL(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"ws://127.0.0.1:9222/devtools/page/ABC123", "ABC123"},
		{"ws://browser-rpa:9222/devtools/page/7646B1750A629EA9", "7646B1750A629EA9"},
		{"", ""},
		{"noslash", ""},
		{"ws://host/devtools/page/", ""},
	}
	for _, c := range cases {
		if got := tabIDFromWSURL(c.in); got != c.want {
			t.Errorf("tabIDFromWSURL(%q) = %q, 期望 %q", c.in, got, c.want)
		}
	}
}

// TestIsLoginURL 验证登录页识别：openRPATab 自动开页后若落在登录页即判定会话过期，
// 误判会导致把正常余额页当成需重登（漏报）或反之（堆积登录标签）。
func TestIsLoginURL(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"https://onebool.com/login", true},
		{"https://x.com/signin", true},
		{"https://x.com/sign-in?next=/app", true},
		{"https://x.com/auth/callback", true},
		{"https://x.com/AUTH", true}, // 大小写不敏感
		{"https://app.cloubic.com/billing", false},
		{"https://opencrow.ai/console/wallet", false},
		{"https://www.bigmodel.cn/finance-center/finance/overview", false},
	}
	for _, c := range cases {
		if got := isLoginURL(c.in); got != c.want {
			t.Errorf("isLoginURL(%q) = %v, 期望 %v", c.in, got, c.want)
		}
	}
}
