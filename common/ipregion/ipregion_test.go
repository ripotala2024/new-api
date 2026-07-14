package ipregion

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLookup_EmptyAndInvalid(t *testing.T) {
	assert.Equal(t, "", Lookup(""), "空 IP 返回空")
	assert.Equal(t, "", Lookup("not-an-ip"), "非法 IP 降级为空")
}

func TestLookup_KnownPublicIP(t *testing.T) {
	// 114.114.114.114 为公网 DNS，ip2region 必有归属地。
	got := Lookup("114.114.114.114")
	assert.NotEmpty(t, got, "已知公网 IP 应解析出非空地区")
}

func TestLookup_PrivateIP(t *testing.T) {
	// 私有地址 ip2region 归为「内网IP」类，只要不 panic、返回字符串即可。
	_ = Lookup("192.168.1.1")
}
