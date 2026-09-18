package shell

import (
	"net/http"

	"github.com/QuantumNous/new-api/token-portal/internal/config"
)

// handleBrand 返回门户品牌文案，供前端登录页/顶栏/页脚使用。
// 公开接口，不含 SK、令牌或站点密钥。
func handleBrand(b config.Brand) http.HandlerFunc {
	// 启动时快照；与 services 一致，运行期不热更新。
	payload := map[string]string{
		"company":       b.Company,
		"short":         b.Short,
		"product":       b.Product,
		"tagline":       b.Tagline,
		"hero_title":    b.HeroTitle,
		"hero_subtitle": b.HeroSubtitle,
		"copyright":     b.Copyright,
		"faq_url":       b.FaqURL,
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, payload)
	}
}
