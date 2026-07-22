package datasource

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// RPA 余额抓取：连接一个已运行的 Chromium 的 CDP 端点，按余额页 URL 匹配其中一个
// 常驻登录标签，attach 后在该页执行适配器抽取 JS，取回余额数值。
//
// 设计约束（与登录态隔离一致）：
//   - 只读：仅 Runtime.evaluate 执行抽取 JS，不导航、不新开/关闭标签，不写 storage，
//     避免污染用户手工登录的常驻标签布局。
//   - 单端点：所有 RPA 站点共用一个浏览器（OPS_RPA_CDP_URL），按 URL 前缀匹配各自标签。

// cdpTab 是 /json 列表里的一个页面标签（仅取用到的字段）。
type cdpTab struct {
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	Title                string `json:"title"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// rpaExtractResult 是抽取 JS 返回 JSON 的 Go 侧映射。
// value 为余额（必填，ok=true 时有效）；today/month/total 为可选消耗字段，
// 页面上取不到时省略（指针 nil），取到即为页面官方数值（币种由 target.RPACurrency 标注）。
type rpaExtractResult struct {
	OK    bool     `json:"ok"`
	Value float64  `json:"value"`
	Today *float64 `json:"today"`
	Week  *float64 `json:"week"`
	Month *float64 `json:"month"`
	Total *float64 `json:"total"`
	Raw   string   `json:"raw"`
	Err   string   `json:"err"`
}

// RPASnapshot 是一次 RPA 抓取的结果快照：余额必有，消耗字段按站点能力可选填充。
type RPASnapshot struct {
	Balance float64  // 余额（必有）
	Today   *float64 // 今日消耗（页面直抓/接口，可选）
	Week    *float64 // 近 7 天消耗（可选）
	Month   *float64 // 本月消耗（可选；自然月或近似窗口）
	Total   *float64 // 累计消耗（可选）
}

// queryRPABalance 连 endpoint 抓取 balanceURL 对应标签的余额与消耗快照。
// endpoint 形如 http://127.0.0.1:9222（HTTP 基址，用于 /json 发现与 ws 拨号）。
// adapterName 决定用哪段抽取 JS。返回快照的币种由调用方按 target.RPACurrency 标注。
func queryRPABalance(ctx context.Context, endpoint, balanceURL, adapterName string) (RPASnapshot, error) {
	ad, ok := lookupRPAAdapter(adapterName)
	if !ok {
		return RPASnapshot{}, fmt.Errorf("rpa: 未知适配器 %q", adapterName)
	}
	tab, err := findRPATab(ctx, endpoint, balanceURL)
	if err != nil {
		// 兜底：目标页没打开（用户误关/导航走）时自动新建标签导航到余额页并重试。
		// 新标签共享 profile 会话，登录态仍在则能抓到；已过期则会被重定向到登录页，
		// openRPATab 侦测到后关掉该标签并返回"需重新登录"，避免登录标签堆积。
		tab, err = openRPATab(ctx, endpoint, balanceURL)
		if err != nil {
			return RPASnapshot{}, err
		}
	}
	raw, err := cdpEvaluate(ctx, tab.WebSocketDebuggerURL, ad.Extract)
	if err != nil {
		return RPASnapshot{}, fmt.Errorf("rpa: 执行抽取失败: %w", err)
	}
	var res rpaExtractResult
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		return RPASnapshot{}, fmt.Errorf("rpa: 抽取结果解析失败: %w (raw=%.80s)", err, raw)
	}
	if !res.OK {
		// 登录态失效识别：no-token（页面无令牌）/auth-expired（接口 401）均属会话过期，
		// 给出明确"请重新登录"文案，替代模糊的 no-balance，便于运维定位该去哪个站重登。
		if res.Err == "no-token" || res.Err == "auth-expired" {
			return RPASnapshot{}, fmt.Errorf("rpa: 登录态已失效，请重新登录（%s）", balanceURL)
		}
		return RPASnapshot{}, fmt.Errorf("rpa: 抽取未命中余额: %s", res.Err)
	}
	return RPASnapshot{Balance: res.Value, Today: res.Today, Week: res.Week, Month: res.Month, Total: res.Total}, nil
}

// openRPATab 自动新建一个标签导航到 balanceURL，轮询等待加载后按 URL 前缀匹配返回。
// 新标签共享浏览器 profile 会话（已验证）：登录态仍在则落在余额页可抓；若被重定向到
// 登录页（会话过期），关闭该临时标签并返回"需重新登录"，防止每轮轮询堆积登录标签。
func openRPATab(ctx context.Context, endpoint, balanceURL string) (cdpTab, error) {
	base := strings.TrimRight(endpoint, "/")
	// PUT /json/new?{url}：新版 Chromium 要求 PUT；GET 已被拒。Host 同 findRPATab 伪装 localhost。
	newURL := base + "/json/new?" + url.QueryEscape(balanceURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, newURL, nil)
	if err != nil {
		return cdpTab{}, err
	}
	req.Host = "localhost"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return cdpTab{}, fmt.Errorf("rpa: 自动打开标签失败: %w", err)
	}
	var created cdpTab
	dec := json.NewDecoder(resp.Body)
	decErr := dec.Decode(&created)
	resp.Body.Close()
	if decErr != nil || created.WebSocketDebuggerURL == "" {
		return cdpTab{}, fmt.Errorf("rpa: 自动打开标签失败: 无法解析新标签信息")
	}
	newTabID := tabIDFromWSURL(created.WebSocketDebuggerURL)

	// 轮询等待页面加载并 URL 稳定：最多 ~10s，命中即返回；被重定向到登录页则清理并报错。
	want := normalizeTabURL(balanceURL)
	deadline := time.Now().Add(10 * time.Second)
	for {
		time.Sleep(1 * time.Second)
		tab, cur, found := lookupTabByID(ctx, endpoint, newTabID)
		if found {
			if strings.HasPrefix(normalizeTabURL(cur), want) {
				tab.WebSocketDebuggerURL = rewriteWSHost(tab.WebSocketDebuggerURL, endpoint)
				return tab, nil
			}
			if isLoginURL(cur) {
				// 会话已过期：新标签被踢到登录页。关掉它避免堆积，返回需重登。
				closeRPATab(ctx, endpoint, newTabID)
				return cdpTab{}, fmt.Errorf("rpa: 登录态已失效，请重新登录（%s）", balanceURL)
			}
		}
		if time.Now().After(deadline) {
			closeRPATab(ctx, endpoint, newTabID)
			return cdpTab{}, fmt.Errorf("rpa: 自动打开标签后未停留在余额页（%s），请确认该站已登录", balanceURL)
		}
	}
}

// lookupTabByID 重新拉取 /json，按标签 id 返回其当前标签对象与 URL（found 表示是否还在）。
func lookupTabByID(ctx context.Context, endpoint, tabID string) (cdpTab, string, bool) {
	listURL := strings.TrimRight(endpoint, "/") + "/json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return cdpTab{}, "", false
	}
	req.Host = "localhost"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return cdpTab{}, "", false
	}
	defer resp.Body.Close()
	var tabs []cdpTab
	if err := json.NewDecoder(resp.Body).Decode(&tabs); err != nil {
		return cdpTab{}, "", false
	}
	for _, t := range tabs {
		if tabIDFromWSURL(t.WebSocketDebuggerURL) == tabID {
			return t, t.URL, true
		}
	}
	return cdpTab{}, "", false
}

// closeRPATab 关闭指定标签（GET /json/close/{id}），best-effort，忽略错误。
func closeRPATab(ctx context.Context, endpoint, tabID string) {
	if tabID == "" {
		return
	}
	closeURL := strings.TrimRight(endpoint, "/") + "/json/close/" + tabID
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, closeURL, nil)
	if err != nil {
		return
	}
	req.Host = "localhost"
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
}

// tabIDFromWSURL 从 ws 调试地址（.../devtools/page/{ID}）末段取标签 id。
func tabIDFromWSURL(wsURL string) string {
	i := strings.LastIndex(wsURL, "/")
	if i < 0 || i+1 >= len(wsURL) {
		return ""
	}
	return wsURL[i+1:]
}

// isLoginURL 判断 URL 是否为登录/鉴权页（会话过期后的典型重定向落点）。
func isLoginURL(u string) bool {
	l := strings.ToLower(u)
	return strings.Contains(l, "/login") || strings.Contains(l, "/signin") ||
		strings.Contains(l, "/sign-in") || strings.Contains(l, "/auth")
}

// findRPATab 拉取 endpoint 的 /json 标签列表，返回 URL 前缀匹配 balanceURL 的首个页面标签。
// 匹配用规范化后的前缀比较，容忍尾部路径/查询串差异。
func findRPATab(ctx context.Context, endpoint, balanceURL string) (cdpTab, error) {
	listURL := strings.TrimRight(endpoint, "/") + "/json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return cdpTab{}, err
	}
	// Chromium 的 CDP HTTP 端点会校验 Host 头：非 localhost/IP 直接拒绝（返回以 "H" 开头的
	// 错误文本，触发 JSON 解析报错）。经 k8s Service 访问时 Host 是服务名（如 browser-rpa:9222），
	// 故强制改写为 localhost；socat/L4 转发不校验 Host，Chromium 收到 localhost 即放行。
	req.Host = "localhost"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return cdpTab{}, fmt.Errorf("rpa: 连接 CDP 端点失败: %w", err)
	}
	defer resp.Body.Close()
	var tabs []cdpTab
	if err := json.NewDecoder(resp.Body).Decode(&tabs); err != nil {
		return cdpTab{}, fmt.Errorf("rpa: 解析标签列表失败: %w", err)
	}
	want := normalizeTabURL(balanceURL)
	for _, t := range tabs {
		if t.Type != "page" || t.WebSocketDebuggerURL == "" {
			continue
		}
		if strings.HasPrefix(normalizeTabURL(t.URL), want) {
			// CDP 返回的 wsURL host 恒为 chromium 内部监听地址（127.0.0.1:9222）；经 Service
			// 访问时须替换为 endpoint 的真实 host，否则会拨回 ops-site 自己的 pod。
			t.WebSocketDebuggerURL = rewriteWSHost(t.WebSocketDebuggerURL, endpoint)
			return t, nil
		}
	}
	return cdpTab{}, fmt.Errorf("rpa: 未找到匹配 %s 的已打开标签（请确认该站已在浏览器中登录并停留在余额页）", balanceURL)
}

// rewriteWSHost 把 CDP 返回的 ws 地址（ws://127.0.0.1:9222/devtools/page/XXX）的 host
// 替换为 endpoint 的 host，使拨号打到真正的 browser-rpa 而非本 pod。解析失败时原样返回。
func rewriteWSHost(wsURL, endpoint string) string {
	ws, err := url.Parse(wsURL)
	if err != nil {
		return wsURL
	}
	ep, err := url.Parse(endpoint)
	if err != nil || ep.Host == "" {
		return wsURL
	}
	ws.Host = ep.Host
	return ws.String()
}

// normalizeTabURL 去掉协议与末尾斜杠，便于前缀匹配（http/https、有无尾斜杠都能对上）。
func normalizeTabURL(u string) string {
	u = strings.TrimSpace(u)
	u = strings.TrimPrefix(u, "https://")
	u = strings.TrimPrefix(u, "http://")
	return strings.TrimRight(u, "/")
}

// cdpEvaluate attach 到给定标签的 ws 调试地址，执行 Runtime.evaluate 返回表达式结果字符串。
func cdpEvaluate(ctx context.Context, wsURL, expression string) (string, error) {
	// API 抽取需在页面上下文串行 fetch 多个统计接口，放宽到 20s 以容纳网络往返。
	dialCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// 同 /json：Chromium 对 ws 升级请求也校验 Host 头，经 Service 访问须伪装成 localhost。
	// 用 DialOptions.Host（覆盖 Request.Host），放 HTTPHeader 里的 Host 不生效。
	conn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		Host: "localhost",
	})
	if err != nil {
		return "", fmt.Errorf("ws 拨号失败: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(4 << 20) // 抽取结果通常很小，4MB 上限足够且防御超大响应

	// Runtime.evaluate：returnByValue 取原始值，awaitPromise 兼容 JS 里可能的 await。
	send := map[string]any{
		"id":     1,
		"method": "Runtime.evaluate",
		"params": map[string]any{
			"expression":    expression,
			"returnByValue": true,
			"awaitPromise":  true,
		},
	}
	if err := wsjson.Write(dialCtx, conn, send); err != nil {
		return "", fmt.Errorf("发送 evaluate 失败: %w", err)
	}

	// 读取直到拿到 id==1 的响应（跳过可能的事件通知）。
	for {
		var msg struct {
			ID     int `json:"id"`
			Result struct {
				Result struct {
					Value json.RawMessage `json:"value"`
				} `json:"result"`
				ExceptionDetails *struct {
					Text string `json:"text"`
				} `json:"exceptionDetails"`
			} `json:"result"`
		}
		if err := wsjson.Read(dialCtx, conn, &msg); err != nil {
			return "", fmt.Errorf("读取 evaluate 响应失败: %w", err)
		}
		if msg.ID != 1 {
			continue
		}
		if msg.Result.ExceptionDetails != nil {
			return "", fmt.Errorf("页面执行异常: %s", msg.Result.ExceptionDetails.Text)
		}
		// value 是被抽取 JS return 的字符串（本身是 JSON），去掉外层 JSON 字符串引号。
		var s string
		if err := json.Unmarshal(msg.Result.Result.Value, &s); err != nil {
			// 兜底：非字符串值直接返回原始字节
			return string(msg.Result.Result.Value), nil
		}
		return s, nil
	}
}
