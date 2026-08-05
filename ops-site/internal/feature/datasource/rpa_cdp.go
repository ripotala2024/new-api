package datasource

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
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
	Balance    float64  // 余额（必有）
	Today      *float64 // 今日消耗（页面直抓/接口，可选）
	Week       *float64 // 近 7 天消耗（可选）
	Month      *float64 // 本月消耗（可选；自然月或近似窗口）
	Total      *float64 // 累计消耗（可选）
	CurrentURL string   // 当前页面 URL（用于登录态检测）
}

// RPACaptchaError 是验证码哨兵错误：openRPATab 检测到登录页有验证码时返回，
// balance_job 的 pollTarget 用 errors.As 识别后发钉钉告警。
type RPACaptchaError struct {
	SiteURL string
}

func (e RPACaptchaError) Error() string {
	return fmt.Sprintf("rpa: 登录页检测到验证码，需人工登录（%s）", e.SiteURL)
}

// RPAAuthExpiredError 是登录态失效哨兵错误：当检测到登录页或 auth-expired 错误码时返回，
// balance_job 的 pollTarget 用 errors.As 识别后发钉钉告警并建议暂停采集。
type RPAAuthExpiredError struct {
	SiteURL string
	Err     error
}

func (e RPAAuthExpiredError) Error() string {
	return fmt.Sprintf("rpa: 登录态已失效（%s）：%v", e.SiteURL, e.Err)
}

// queryRPABalance 连 endpoint 抓取 balanceURL 对应标签的余额与消耗快照。
// endpoint 形如 http://127.0.0.1:9222（HTTP 基址，用于 /json 发现与 ws 拨号）。
// adapterName 决定用哪段抽取 JS。bookmarksPath 为 Chromium 书签文件路径（空则跳过）。
// loginURLPattern 为自定义登录页 URL 正则模式（空则走通用规则）。
func queryRPABalance(ctx context.Context, endpoint, balanceURL, adapterName, bookmarksPath, loginURLPattern string) (RPASnapshot, error) {
	ad, ok := lookupRPAAdapter(adapterName)
	if !ok {
		return RPASnapshot{}, fmt.Errorf("rpa: 未知适配器 %q", adapterName)
	}
	tab, err := findRPATab(ctx, endpoint, balanceURL)
	if err != nil {
		// 兜底：目标页没打开时，先查收藏夹再用配置 URL 自动打开。
		// 收藏夹 URL 优先：运营在浏览器里收藏的是最新正确 URL，可兜底配置 URL 过期/写错。
		openURL := balanceURL
		if bookmarksPath != "" {
			if bk := findFromBookmarks(bookmarksPath, balanceURL); bk != "" {
				openURL = bk
			}
		}
		tab, err = openRPATab(ctx, endpoint, openURL, loginURLPattern)
		if err != nil {
			return RPASnapshot{}, err
		}
	}
	// DOM 型站点：抓取前刷新页面，确保读到最新渲染值（而非旧缓存快照）。
	if ad.ReloadBeforeExtract {
		if rerr := reloadAndWait(ctx, tab.WebSocketDebuggerURL); rerr != nil {
			_ = rerr // 刷新失败不中断，旧值好过无值
		}
	}
	// DOM 型站点（SPA）：reloadAndWait 只保证 readyState=complete（HTML/资源就绪），
	// 但余额是页面 JS 异步拉接口后再渲染的，此刻抽取常抽到 no-balance（元素尚未出现）。
	// 故对 DOM 型带重试地抽取：命中即返回；no-balance 则等待后重试，直到渲染出或超时。
	res, err := extractWithRetry(ctx, tab.WebSocketDebuggerURL, ad.Extract, ad.ReloadBeforeExtract)
	if err != nil {
		return RPASnapshot{}, err
	}
	if !res.OK {
		// 登录态失效识别：no-token（页面无令牌）/auth-expired（接口 401）均属会话过期，
		// 给出明确"请重新登录"文案，替代模糊的 no-balance，便于运维定位该去哪个站重登。
		if res.Err == "no-token" || res.Err == "auth-expired" {
			return RPASnapshot{}, RPAAuthExpiredError{SiteURL: balanceURL, Err: fmt.Errorf("登录态已失效（%s）", res.Err)}
		}
		return RPASnapshot{}, fmt.Errorf("rpa: 抽取未命中余额: %s", res.Err)
	}
	return RPASnapshot{Balance: res.Value, Today: res.Today, Week: res.Week, Month: res.Month, Total: res.Total}, nil
}

// openRPATab 自动新建一个标签导航到 balanceURL，轮询等待加载后按 URL 前缀匹配返回。
// 新标签共享浏览器 profile 会话（已验证）：登录态仍在则落在余额页可抓；若被重定向到
// 登录页（会话过期），关闭该临时标签并返回"需重新登录"，防止每轮轮询堆积登录标签。
// loginURLPattern 为自定义登录页正则模式（空则走通用规则）。
func openRPATab(ctx context.Context, endpoint, balanceURL, loginURLPattern string) (cdpTab, error) {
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
			if isLoginURL(cur, loginURLPattern) {
				// 会话已过期：新标签被踢到登录页。检测是否有验证码——有则关标签返回哨兵错误，
				// 让 pollTarget 发钉钉告警通知运营人工登录；无验证码则返回普通需重登错误。
				wsURL := rewriteWSHost(tab.WebSocketDebuggerURL, endpoint)
				if hasCaptcha, _ := detectCaptcha(ctx, wsURL); hasCaptcha {
					closeRPATab(ctx, endpoint, newTabID)
					return cdpTab{}, RPACaptchaError{SiteURL: balanceURL}
				}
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
// isLoginURL 判定 URL 是否为登录页。customPattern 非空时优先用正则匹配；
// 空则走通用规则（路径含 /login | /signin | /sign-in | /auth）。
func isLoginURL(u string, customPattern string) bool {
	if customPattern != "" {
		// 尝试编译并匹配自定义正则；编译失败或不匹配时回退通用规则。
		if re, err := regexp.Compile(customPattern); err == nil && re.MatchString(u) {
			return true
		}
	}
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
					Text       string `json:"text"`
					Exception  *struct {
						Description string `json:"description"`
					} `json:"exception"`
					LineNumber   int `json:"lineNumber"`
					ColumnNumber int `json:"columnNumber"`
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
			ed := msg.Result.ExceptionDetails
			errMsg := ed.Text
			if ed.Exception != nil && ed.Exception.Description != "" {
				errMsg = ed.Exception.Description
			}
			if ed.LineNumber > 0 || ed.ColumnNumber > 0 {
				errMsg = fmt.Sprintf("%s (line %d, col %d)", errMsg, ed.LineNumber, ed.ColumnNumber)
			}
			return "", fmt.Errorf("页面执行异常: %s", errMsg)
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

// isDefinitiveExtract 判定一次抽取结果是否已确定、无需再重试：
//   - 登录态失效（no-token / auth-expired）：确定性失败，立即返回让上层报"需重登"。
//   - 成功命中：一般直接接受；但 DOM 型 SPA（如 kimi）reload 后骨架期会短暂把余额渲染成
//     "￥ 0" 占位，此时 ok:true 但 value==0 并非真实余额，视为未确定，继续重试等真实值。
//     重试用尽仍为 0 由上层接受（真实 0 余额值得后续告警，多等几轮无妨）。
//   - no-balance（余额元素未渲染）：未确定，继续重试。
func isDefinitiveExtract(res rpaExtractResult, isDOM bool) bool {
	if res.Err == "no-token" || res.Err == "auth-expired" {
		return true
	}
	return res.OK && !(isDOM && res.Value == 0)
}

// extractWithRetry 执行抽取 JS 并解析结果。isDOM=true（DOM 型 SPA 站点）时带重试：
// reloadAndWait 只保证 readyState=complete，但 SPA 的余额是异步拉接口后再渲染的，
// 首次抽取常抽到 no-balance（余额元素尚未挂载）。故对 no-balance 结果等待后重试，
// 直到余额渲染出来或超时；其他结果（成功、no-token、auth-expired 等）立即返回不重试。
// isDOM=false（API 型站点）不重试：其 JS 内部已 await fetch，一次即拿到确定结果。
func extractWithRetry(ctx context.Context, wsURL, expr string, isDOM bool) (rpaExtractResult, error) {
	const maxAttempts = 6                       // 最多 6 次
	const interval = 1500 * time.Millisecond    // 每次间隔 1.5s（DOM 型总计 ~7.5s 覆盖 SPA 渲染）
	var lastRes rpaExtractResult
	var lastErr error
	attempts := 1
	if isDOM {
		attempts = maxAttempts
	}
	for i := 0; i < attempts; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return rpaExtractResult{}, ctx.Err()
			case <-time.After(interval):
			}
		}
		raw, err := cdpEvaluate(ctx, wsURL, expr)
		if err != nil {
			lastErr = fmt.Errorf("rpa: 执行抽取失败: %w", err)
			continue // 通信瞬时错误也重试
		}
		var res rpaExtractResult
		if err := json.Unmarshal([]byte(raw), &res); err != nil {
			lastErr = fmt.Errorf("rpa: 抽取结果解析失败: %w (raw=%.80s)", err, raw)
			continue
		}
		lastRes, lastErr = res, nil
		// 拿到确定性结果即返回，否则（no-balance / DOM 型可疑 0）落入下一轮重试。
		if isDefinitiveExtract(res, isDOM) {
			return res, nil
		}
	}
	if lastErr != nil {
		return rpaExtractResult{}, lastErr
	}
	return lastRes, nil // 重试用尽仍 no-balance，返回最后一次结果由上层报错
}

// reloadAndWait 刷新标签页并等待 document.readyState === 'complete'，最多等 10s。
// 用于 DOM 型站点（deepseek/kimi）抓取前确保页面内容是最新的。
func reloadAndWait(ctx context.Context, wsURL string) error {
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{Host: "localhost"})
	if err != nil {
		return fmt.Errorf("reloadAndWait 拨号失败: %w", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(4 << 20)

	// 1. 发 Page.reload
	reload := map[string]any{"id": 1, "method": "Page.reload", "params": map[string]any{"ignoreCache": false}}
	if err := wsjson.Write(dialCtx, conn, reload); err != nil {
		return fmt.Errorf("reloadAndWait reload 发送失败: %w", err)
	}
	// 等 id=1 的 ack（空 result 即可）
	for {
		var m map[string]any
		if err := wsjson.Read(dialCtx, conn, &m); err != nil {
			return err
		}
		if id, _ := m["id"].(float64); int(id) == 1 {
			break
		}
	}

	// 2. 轮询 readyState，每 500ms 一次，最多 10s
	deadline := time.Now().Add(10 * time.Second)
	for {
		if time.Now().After(deadline) {
			return nil // 超时不报错，让上层继续抓取
		}
		time.Sleep(500 * time.Millisecond)
		const readyExpr = `document.readyState`
		check := map[string]any{"id": 2, "method": "Runtime.evaluate",
			"params": map[string]any{"expression": readyExpr, "returnByValue": true}}
		if err := wsjson.Write(dialCtx, conn, check); err != nil {
			return nil
		}
		var resp struct {
			ID     int `json:"id"`
			Result struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			} `json:"result"`
		}
		for {
			if err := wsjson.Read(dialCtx, conn, &resp); err != nil {
				return nil
			}
			if resp.ID == 2 {
				break
			}
		}
		if resp.Result.Result.Value == "complete" {
			return nil
		}
	}
}

// detectCaptcha 检测页面是否存在验证码 DOM 元素（腾讯/Google/Cloudflare/通用）。
// 返回 (true, nil) 表示检测到验证码；(false, nil) 表示未检测到；err 为 CDP 通信错误。
func detectCaptcha(ctx context.Context, wsURL string) (bool, error) {
	const js = `!!document.querySelector(` +
		`'[class*="captcha"],[class*="recaptcha"],[class*="turnstile"],' +` +
		`'[class*="verify"],[class*="slide-verify"],[class*="tencent-captcha"],' +` +
		`'iframe[src*="captcha"],iframe[src*="recaptcha"],iframe[src*="challenges.cloudflare"]'` +
		`)`
	dialCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{Host: "localhost"})
	if err != nil {
		return false, err
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(1 << 20)

	send := map[string]any{"id": 1, "method": "Runtime.evaluate",
		"params": map[string]any{"expression": js, "returnByValue": true}}
	if err := wsjson.Write(dialCtx, conn, send); err != nil {
		return false, err
	}
	for {
		var msg struct {
			ID     int `json:"id"`
			Result struct {
				Result struct {
					Value json.RawMessage `json:"value"`
				} `json:"result"`
			} `json:"result"`
		}
		if err := wsjson.Read(dialCtx, conn, &msg); err != nil {
			return false, err
		}
		if msg.ID != 1 {
			continue
		}
		var v bool
		_ = json.Unmarshal(msg.Result.Result.Value, &v)
		return v, nil
	}
}

// findFromBookmarks 读取 Chromium 书签文件（JSON 格式），递归搜索 host 匹配 balanceURL 的书签，
// 返回第一个匹配的完整 URL。文件不存在、格式错误、或未找到时返回空串。
func findFromBookmarks(bookmarksPath, balanceURL string) string {
	data, err := os.ReadFile(bookmarksPath)
	if err != nil {
		return ""
	}
	var root struct {
		Roots map[string]json.RawMessage `json:"roots"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return ""
	}
	wantHost := urlHost(balanceURL)
	if wantHost == "" {
		return ""
	}
	for _, raw := range root.Roots {
		if u := searchBookmarkNode(raw, wantHost); u != "" {
			return u
		}
	}
	return ""
}

// searchBookmarkNode 递归搜索单个书签节点树，返回 host 匹配 wantHost 的首条书签 URL。
func searchBookmarkNode(raw json.RawMessage, wantHost string) string {
	var node struct {
		Type     string            `json:"type"`
		URL      string            `json:"url"`
		Children []json.RawMessage `json:"children"`
	}
	if err := json.Unmarshal(raw, &node); err != nil {
		return ""
	}
	if node.Type == "url" {
		if urlHost(node.URL) == wantHost {
			return node.URL
		}
		return ""
	}
	for _, child := range node.Children {
		if u := searchBookmarkNode(child, wantHost); u != "" {
			return u
		}
	}
	return ""
}

// urlHost 从 URL 字符串提取 host（去 scheme、去路径），解析失败返回空串。
func urlHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

// CDPHealth 描述CDP连接的健康状态。
type CDPHealth struct {
	BrowserVersion string `json:"browser_version"` // Chrome版本
	WebSocketURL   string `json:"ws_url"`          // WebSocket调试地址
	UserAgent      string `json:"user_agent"`      // User-Agent
	ActiveTabs     int    `json:"active_tabs"`     // 活跃标签页数
}

// probeCDPHealth 探测CDP端点健康状态：调用 /json/version 获取浏览器元数据，
// 并通过 /json 获取活跃标签页数，验证端点可用性。
func probeCDPHealth(ctx context.Context, endpoint string) (*CDPHealth, error) {
	// 1. 调用 /json/version 获取浏览器元数据
	versionURL := endpoint + "/json/version"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, versionURL, nil)
	if err != nil {
		return nil, fmt.Errorf("构造请求失败: %w", err)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("CDP端点不可达: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("CDP端点返回HTTP %d", resp.StatusCode)
	}

	var versionInfo struct {
		Browser              string `json:"Browser"`
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
		UserAgent            string `json:"User-Agent"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&versionInfo); err != nil {
		return nil, fmt.Errorf("解析版本信息失败: %w", err)
	}

	// 2. 调用 /json 获取标签页列表（验证基础可用性）
	tabsURL := endpoint + "/json"
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, tabsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("构造标签页请求失败: %w", err)
	}

	resp2, err := client.Do(req2)
	if err != nil {
		return nil, fmt.Errorf("获取标签页列表失败: %w", err)
	}
	defer resp2.Body.Close()

	if resp2.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("标签页端点返回HTTP %d", resp2.StatusCode)
	}

	var tabs []cdpTab
	if err := json.NewDecoder(resp2.Body).Decode(&tabs); err != nil {
		return nil, fmt.Errorf("解析标签页列表失败: %w", err)
	}

	// 计数活跃的page类型标签页
	activeCount := 0
	for _, t := range tabs {
		if t.Type == "page" {
			activeCount++
		}
	}

	return &CDPHealth{
		BrowserVersion: versionInfo.Browser,
		WebSocketURL:   versionInfo.WebSocketDebuggerURL,
		UserAgent:      versionInfo.UserAgent,
		ActiveTabs:     activeCount,
	}, nil
}
