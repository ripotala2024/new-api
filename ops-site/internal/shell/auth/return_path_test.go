package auth

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// 登录回跳只允许站内路径：登录页脚本会直接导航到该值，任何能被浏览器解析成外站的写法
// （协议相对地址、反斜杠、被浏览器删掉的制表符/换行等控制字符）都必须退回首页。
func TestSafeReturnPathKeepsSiteRelativePaths(t *testing.T) {
	for _, raw := range []string{
		"/",
		"/app/",
		"/app/#%2Ff%2Ferrmon%2Fdetail%3Fevent%3D12",
		"/f/errmon/detail?event=12",
		"/%09/still-same-origin",
	} {
		assert.Equal(t, raw, safeReturnPath(raw), raw)
	}
}

func TestSafeReturnPathRejectsOffSiteTargets(t *testing.T) {
	for _, raw := range []string{
		"",
		"https://evil.example/",
		"//evil.example",
		"/\\evil.example",
		"/\t/evil.example",
		"/\n/evil.example",
		"/\x00/evil.example",
		"/\u0085/evil.example",
		"relative/path",
	} {
		assert.Equal(t, "/", safeReturnPath(raw), "%q", raw)
	}
}
