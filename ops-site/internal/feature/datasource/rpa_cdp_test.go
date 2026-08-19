package datasource

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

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

// TestIsDefinitiveExtract 锁定抽取结果的"是否无需重试"契约：
//   - 登录态失效恒立即返回（无论 ok/DOM）；
//   - DOM 型成功但 value==0 视为骨架占位，须重试（返回 false），非 0 才接受；
//   - API 型成功即接受，包括真实 0 余额（不重试）；
//   - no-balance 须重试。
// 该契约直接决定 kimi 等 SPA reload 后是否会把占位 "￥ 0" 误当真实余额，属真实行为回归点。
func TestIsDefinitiveExtract(t *testing.T) {
	cases := []struct {
		name  string
		res   rpaExtractResult
		isDOM bool
		want  bool
	}{
		{"DOM 成功非0 立即接受", rpaExtractResult{OK: true, Value: 28613}, true, true},
		{"DOM 成功为0 视为占位须重试", rpaExtractResult{OK: true, Value: 0}, true, false},
		{"API 成功非0 立即接受", rpaExtractResult{OK: true, Value: 12.5}, false, true},
		{"API 成功为0 是真实余额 立即接受", rpaExtractResult{OK: true, Value: 0}, false, true},
		{"no-balance 须重试(DOM)", rpaExtractResult{OK: false, Err: "no-balance"}, true, false},
		{"no-balance 须重试(API)", rpaExtractResult{OK: false, Err: "no-balance"}, false, false},
		{"no-token 恒立即返回(DOM)", rpaExtractResult{OK: false, Err: "no-token"}, true, true},
		{"auth-expired 恒立即返回(API)", rpaExtractResult{OK: false, Err: "auth-expired"}, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, isDefinitiveExtract(c.res, c.isDOM))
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

// TestFindFromBookmarks 验证书签文件解析与 host 匹配：findFromBookmarks 是收藏夹 URL
// 备源的核心——解析出错或 host 不匹配时必须静默返回空串，不能影响主流程。
func TestFindFromBookmarks(t *testing.T) {
	// 构造一个最小的 Chromium bookmarks JSON
	const bookmarks = `{
  "roots": {
    "bookmark_bar": {
      "type": "folder",
      "children": [
        {"type": "url", "url": "https://app.cloubic.com/billing", "name": "Cloubic 余额"},
        {"type": "url", "url": "https://platform.deepseek.com/usage", "name": "DeepSeek 用量"},
        {
          "type": "folder",
          "children": [
            {"type": "url", "url": "https://opencrow.ai/console/wallet", "name": "OpenCrow"}
          ]
        }
      ]
    },
    "other": {"type": "folder", "children": []}
  }
}`
	f := t.TempDir() + "/Bookmarks"
	if err := os.WriteFile(f, []byte(bookmarks), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		balanceURL string
		want       string
	}{
		// 顶层书签命中
		{"https://app.cloubic.com/billing", "https://app.cloubic.com/billing"},
		// 子文件夹里的书签命中
		{"https://opencrow.ai/console/wallet", "https://opencrow.ai/console/wallet"},
		// host 相同但路径不同也能命中（只匹配 host）
		{"https://platform.deepseek.com/some-other-path", "https://platform.deepseek.com/usage"},
		// 不在书签里 → 空串
		{"https://www.krill-ai.com/app", ""},
		// 空 bookmarksPath → 空串
		{"https://app.cloubic.com/billing", ""},
	}

	for i, c := range cases {
		bpath := f
		if i == len(cases)-1 {
			bpath = "" // 最后一条测空路径
		}
		got := findFromBookmarks(bpath, c.balanceURL)
		if got != c.want {
			t.Errorf("[%d] findFromBookmarks(%q) = %q, 期望 %q", i, c.balanceURL, got, c.want)
		}
	}
}

// TestFindFromBookmarks_InvalidFile 验证文件不存在/格式错误时静默返回空串，不 panic。
func TestFindFromBookmarks_InvalidFile(t *testing.T) {
	if got := findFromBookmarks("/nonexistent/path/Bookmarks", "https://x.com"); got != "" {
		t.Errorf("不存在的文件应返回空串，got %q", got)
	}
	f := t.TempDir() + "/Bookmarks"
	os.WriteFile(f, []byte("not json"), 0o644)
	if got := findFromBookmarks(f, "https://x.com"); got != "" {
		t.Errorf("格式错误的文件应返回空串，got %q", got)
	}
}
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
		if got := isLoginURL(c.in, ""); got != c.want {
			t.Errorf("isLoginURL(%q, \"\") = %v, 期望 %v", c.in, got, c.want)
		}
	}
}
