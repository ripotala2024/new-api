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
