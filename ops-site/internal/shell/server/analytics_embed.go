package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
)

const analyticsEmbedAudience = "analytics-embed-v1"

// resolveEnvAnalyticsTarget 读取全局环境变量配置的分析站嵌入目标（向后兼容未在运营站点配置时的回退）。
func resolveEnvAnalyticsTarget() (*url.URL, string, bool) {
	secret := strings.TrimSpace(os.Getenv("OPS_ANALYTICS_EMBED_SKEY_SECRET"))
	if len(secret) < 32 {
		return nil, "", false
	}
	target, ok := station.NormalizeAnalyticsOrigin(os.Getenv("OPS_ANALYTICS_EMBED_URL"))
	if !ok {
		return nil, "", false
	}
	return target, secret, true
}

// resolveAnalyticsTarget 按优先顺序解析嵌入分析站目标：
// 1. 显式传入 station 参数时，只取该运营站点配置的分析站地址与密钥（不跨站串用）；
// 2. 未传 station 时，优先取默认站，其次首个已配置分析站的运营站点，最后回退全局环境变量。
func (s *Server) resolveAnalyticsTarget(stationID string) (*url.URL, string, int, string) {
	stationID = strings.TrimSpace(stationID)
	if stationID != "" {
		if s.opts.Deps.Stations == nil {
			return nil, "", http.StatusServiceUnavailable, "analytics embedding not configured"
		}
		st, ok := s.opts.Deps.Stations.Get(stationID)
		if !ok {
			return nil, "", http.StatusNotFound, "station not found"
		}
		if len(st.AnalyticsSK) >= 32 {
			if target, valid := station.NormalizeAnalyticsOrigin(st.AnalyticsURL); valid {
				return target, st.AnalyticsSK, 0, ""
			}
		}
		return nil, "", http.StatusServiceUnavailable, "analytics embedding not configured for station"
	}

	if s.opts.Deps.Stations != nil {
		if def := s.opts.Deps.Stations.Default(); def.HasAnalytics() {
			if target, valid := station.NormalizeAnalyticsOrigin(def.AnalyticsURL); valid {
				return target, def.AnalyticsSK, 0, ""
			}
		}
		for _, st := range s.opts.Deps.Stations.All() {
			if st.HasAnalytics() {
				if target, valid := station.NormalizeAnalyticsOrigin(st.AnalyticsURL); valid {
					return target, st.AnalyticsSK, 0, ""
				}
			}
		}
	}

	if target, secret, ok := resolveEnvAnalyticsTarget(); ok {
		return target, secret, 0, ""
	}
	return nil, "", http.StatusServiceUnavailable, "analytics embedding not configured"
}

func (s *Server) analyticsEmbed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// The existing gate authenticates the operator. Initially issue all-warehouse
	// read access only to the environment super-admin, not station-limited RBAC users.
	user := s.currentUser(r)
	if !s.isSuperAdmin(user) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	page := r.URL.Query().Get("page")
	if page == "" {
		page = "overview"
	}
	if page != "overview" && page != "logs" && page != "rank" && page != "bills" {
		http.Error(w, "invalid analytics page", http.StatusBadRequest)
		return
	}
	target, secret, errCode, errMsg := s.resolveAnalyticsTarget(r.URL.Query().Get("station"))
	if errCode != 0 {
		http.Error(w, errMsg, errCode)
		return
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		http.Error(w, "ticket unavailable", http.StatusServiceUnavailable)
		return
	}
	claims := map[string]any{
		"aud":   analyticsEmbedAudience,
		"sub":   user,
		"page":  page,
		"nonce": hex.EncodeToString(nonce[:]),
		"exp":   time.Now().Add(90 * time.Second).Unix(),
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		http.Error(w, "ticket unavailable", http.StatusServiceUnavailable)
		return
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(analyticsEmbedAudience + "|" + body))
	ticket := body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	target.Path = "/"
	target.RawQuery = url.Values{"embed": {"1"}, "page": {page}}.Encode()
	// Fragment stays out of reverse-proxy access logs and Referer headers.
	target.Fragment = url.Values{"skey": {ticket}}.Encode()
	http.Redirect(w, r, target.String(), http.StatusSeeOther)
}
