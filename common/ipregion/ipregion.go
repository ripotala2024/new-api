package ipregion

import (
	_ "embed"
	"net"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

//go:embed ip2region.xdb
var xdbBytes []byte

var (
	searcher *xdb.Searcher
	initOnce sync.Once
)

func getSearcher() *xdb.Searcher {
	initOnce.Do(func() {
		version, err := xdb.VersionFromName("IPv4")
		if err != nil {
			common.SysError("ipregion: failed to resolve xdb version: " + err.Error())
			return
		}
		s, err := xdb.NewWithBuffer(version, xdbBytes)
		if err != nil {
			common.SysError("ipregion: failed to init searcher: " + err.Error())
			return
		}
		searcher = s
	})
	return searcher
}

// Lookup 返回 ip 的「国家·省·市」。空/非法 IP、解析失败或初始化失败一律返回 ""。
// NewWithBuffer 创建的 searcher 并发安全，可全局共享。
func Lookup(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" || net.ParseIP(ip) == nil {
		return ""
	}
	s := getSearcher()
	if s == nil {
		return ""
	}
	region, err := s.Search(ip)
	if err != nil {
		return ""
	}
	return formatRegion(region)
}

// formatRegion 把 ip2region 的「国家|区域|省|市|ISP」五段裁剪为「国家·省·市」，
// 跳过空段与占位符 "0"。
func formatRegion(raw string) string {
	parts := strings.Split(raw, "|")
	if len(parts) < 5 {
		return ""
	}
	pick := []string{parts[0], parts[2], parts[3]} // 国家 / 省 / 市
	out := make([]string, 0, 3)
	for _, p := range pick {
		p = strings.TrimSpace(p)
		if p != "" && p != "0" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "·")
}
