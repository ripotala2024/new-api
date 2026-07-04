package common

import "os"

// initSiteIdentity 从 SITE_NAME 环境变量初始化区域站标识。
// 每个区域站部署时注入固定值：zy-cn / zy-intl / lm。
func initSiteIdentity() {
	if v := os.Getenv("SITE_NAME"); v != "" {
		SiteName = v
	}
}
