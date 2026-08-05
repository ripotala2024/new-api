// Package viewer 实现令牌自助查询功能。
package viewer

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/station"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/upstream"
	"github.com/QuantumNous/new-api/token-viewer/internal/shell"
)

// Feature 实现令牌查看器。
type Feature struct {
	stations *station.Registry
	upstream func(stationID string) upstream.Upstream
	logger   *slog.Logger
}

// NewFeature 构造 viewer feature。
func NewFeature() *Feature {
	return &Feature{}
}

// Mount 挂载路由。
func (f *Feature) Mount(r shell.Router, deps shell.Deps) {
	f.stations = deps.Stations
	f.upstream = deps.Upstream
	f.logger = deps.Logger

	// 登录页
	r.Handle(http.MethodGet, "/", f.serveLoginPage)
	// 站点列表
	r.Handle(http.MethodGet, "/api/stations", f.handleStations)
	// 登录接口
	r.Handle(http.MethodPost, "/api/login", f.handleLogin)
	// 查询令牌信息
	r.Handle(http.MethodGet, "/api/token/info", f.handleTokenInfo)
	// 查询令牌日志
	r.Handle(http.MethodGet, "/api/token/logs", f.handleTokenLogs)
	// Dashboard 页面
	r.Handle(http.MethodGet, "/dashboard.html", f.serveDashboard)
}

// serveLoginPage 返回登录页 HTML。
func (f *Feature) serveLoginPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(loginHTML))
}

// handleLogin 处理令牌登录。
func (f *Feature) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token     string `json:"token"`
		StationID string `json:"station_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}

	if req.Token == "" || req.StationID == "" {
		http.Error(w, "token and station_id required", http.StatusBadRequest)
		return
	}

	// 验证 station 是否存在
	s := f.stations.Get(req.StationID)
	if s == nil {
		http.Error(w, "invalid station", http.StatusBadRequest)
		return
	}

	// 通过调用主站 API 验证令牌有效性（搜索令牌）
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	up := f.upstream(req.StationID)
	if up == nil {
		http.Error(w, "upstream unavailable", http.StatusInternalServerError)
		return
	}

	// 使用 TokenSearch 查询令牌（按 token 前缀搜索）
	tokens, _, err := up.TokenSearch(ctx, upstream.TokenFilter{
		Token: req.Token,
	}, 1, 1)
	if err != nil {
		f.logger.Error("令牌验证失败", "error", err)
		http.Error(w, "token verification failed", http.StatusUnauthorized)
		return
	}

	if len(tokens) == 0 {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}

	token := tokens[0]
	if token.Status != 1 {
		http.Error(w, "token disabled or expired", http.StatusUnauthorized)
		return
	}

	// 返回 session token（简单实现：直接返回令牌 ID + station）
	resp := map[string]any{
		"success":    true,
		"token_id":   token.ID,
		"token_name": token.Name,
		"station_id": req.StationID,
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// handleTokenInfo 查询令牌信息（余额、状态）。
func (f *Feature) handleTokenInfo(w http.ResponseWriter, r *http.Request) {
	stationID := r.URL.Query().Get("station_id")
	tokenIDStr := r.URL.Query().Get("token_id")
	if stationID == "" || tokenIDStr == "" {
		http.Error(w, "station_id and token_id required", http.StatusBadRequest)
		return
	}

	tokenID, err := strconv.ParseInt(tokenIDStr, 10, 64)
	if err != nil {
		http.Error(w, "invalid token_id", http.StatusBadRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	up := f.upstream(stationID)
	if up == nil {
		http.Error(w, "upstream unavailable", http.StatusInternalServerError)
		return
	}

	// 查询令牌列表（通过分页搜索找到目标令牌）
	tokens, _, err := up.TokenList(ctx, 1, 100)
	if err != nil {
		f.logger.Error("查询令牌失败", "error", err)
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}

	var target *upstream.TokenRow
	for i := range tokens {
		if tokens[i].ID == tokenID {
			target = &tokens[i]
			break
		}
	}

	if target == nil {
		http.Error(w, "token not found", http.StatusNotFound)
		return
	}

	// 获取货币配置
	currencyCfg, err := up.CurrencyConfig(ctx)
	if err != nil {
		f.logger.Warn("获取货币配置失败，使用默认", "error", err)
		currencyCfg = upstream.CurrencyConfig{
			QuotaPerUnit:    500000,
			QuotaDisplayType: upstream.QuotaDisplayUSD,
		}
	}

	// 换算显示金额
	remainDisplay := currencyCfg.QuotaToDisplay(target.RemainQuota)
	usedDisplay := currencyCfg.QuotaToDisplay(target.UsedQuota)
	_, symbol, _ := currencyCfg.DisplayScale()

	resp := map[string]any{
		"id":             target.ID,
		"name":           target.Name,
		"status":         target.Status,
		"remain_quota":   target.RemainQuota,
		"used_quota":     target.UsedQuota,
		"remain_display": remainDisplay,
		"used_display":   usedDisplay,
		"currency_symbol": symbol,
		"unlimited_quota": target.UnlimitedQuota,
		"expired_time":   target.ExpiredTime,
		"created_time":   target.CreatedTime,
		"accessed_time":  target.AccessedTime,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// handleTokenLogs 查询令牌日志。
func (f *Feature) handleTokenLogs(w http.ResponseWriter, r *http.Request) {
	stationID := r.URL.Query().Get("station_id")
	tokenIDStr := r.URL.Query().Get("token_id")
	pageStr := r.URL.Query().Get("page")
	pageSizeStr := r.URL.Query().Get("page_size")

	if stationID == "" || tokenIDStr == "" {
		http.Error(w, "station_id and token_id required", http.StatusBadRequest)
		return
	}

	tokenID, err := strconv.ParseInt(tokenIDStr, 10, 64)
	if err != nil {
		http.Error(w, "invalid token_id", http.StatusBadRequest)
		return
	}

	page := 1
	if pageStr != "" {
		page, _ = strconv.Atoi(pageStr)
		if page < 1 {
			page = 1
		}
	}

	pageSize := 20
	if pageSizeStr != "" {
		pageSize, _ = strconv.Atoi(pageSizeStr)
		if pageSize < 1 || pageSize > 100 {
			pageSize = 20
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	up := f.upstream(stationID)
	if up == nil {
		http.Error(w, "upstream unavailable", http.StatusInternalServerError)
		return
	}

	// 使用 SQL 查询该令牌的日志（因为 LogList 不支持按 token_id 过滤）
	sql := `SELECT id, type, created_at, channel_id, username, token_name, model_name,
	               quota, prompt_tokens, completion_tokens, use_time, content
	        FROM logs
	        WHERE token_id = $1
	        ORDER BY created_at DESC
	        LIMIT $2 OFFSET $3`

	result, err := up.SQLQuery(ctx, sql, pageSize+1)
	if err != nil {
		// 如果 SQLQuery 不可用，回退到 LogList 全量拉取后过滤
		f.logger.Warn("SQLQuery 不可用，回退到 LogList", "error", err)
		logs, total, err := up.LogList(ctx, upstream.LogFilter{}, page, pageSize*10)
		if err != nil {
			f.logger.Error("查询日志失败", "error", err)
			http.Error(w, "query logs failed", http.StatusInternalServerError)
			return
		}

		// 过滤出该令牌的日志
		var filtered []upstream.LogRow
		for _, log := range logs {
			if log.TokenID == tokenID {
				filtered = append(filtered, log)
				if len(filtered) >= pageSize {
					break
				}
			}
		}

		resp := map[string]any{
			"logs":  filtered,
			"total": total,
			"page":  page,
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
		return
	}

	// 解析 SQLQuery 结果
	var logs []map[string]any
	for _, row := range result.Rows {
		if len(row) < 12 {
			continue
		}
		log := map[string]any{
			"id":                getInt64(row[0]),
			"type":              getInt(row[1]),
			"created_at":        getInt64(row[2]),
			"channel_id":        getInt64(row[3]),
			"username":          getString(row[4]),
			"token_name":        getString(row[5]),
			"model_name":        getString(row[6]),
			"quota":             getInt64(row[7]),
			"prompt_tokens":     getInt64(row[8]),
			"completion_tokens": getInt64(row[9]),
			"use_time":          getInt64(row[10]),
			"content":           getString(row[11]),
		}
		logs = append(logs, log)
	}

	resp := map[string]any{
		"logs":  logs,
		"total": len(logs),
		"page":  page,
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

// 辅助函数：类型转换
func getInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		i, _ := strconv.ParseInt(x, 10, 64)
		return i
	default:
		return 0
	}
}

func getInt(v any) int {
	return int(getInt64(v))
}

func getString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

const loginHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>令牌查询 - 登录</title>
    <style>
        * { margin: 0; padding: 0; box-sizing: border-box; }
        body {
            font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
            min-height: 100vh;
            display: flex;
            align-items: center;
            justify-content: center;
            padding: 20px;
        }
        .container {
            background: white;
            border-radius: 12px;
            box-shadow: 0 20px 60px rgba(0,0,0,0.3);
            width: 100%;
            max-width: 420px;
            padding: 40px;
        }
        h1 {
            font-size: 28px;
            color: #333;
            margin-bottom: 30px;
            text-align: center;
        }
        .form-group {
            margin-bottom: 20px;
        }
        label {
            display: block;
            margin-bottom: 8px;
            color: #555;
            font-weight: 500;
        }
        input, select {
            width: 100%;
            padding: 12px 15px;
            border: 2px solid #e0e0e0;
            border-radius: 8px;
            font-size: 15px;
            transition: border-color 0.3s;
        }
        input:focus, select:focus {
            outline: none;
            border-color: #667eea;
        }
        .btn {
            width: 100%;
            padding: 14px;
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
            color: white;
            border: none;
            border-radius: 8px;
            font-size: 16px;
            font-weight: 600;
            cursor: pointer;
            transition: transform 0.2s, box-shadow 0.2s;
        }
        .btn:hover {
            transform: translateY(-2px);
            box-shadow: 0 8px 20px rgba(102, 126, 234, 0.4);
        }
        .btn:active {
            transform: translateY(0);
        }
        .error {
            background: #fee;
            color: #c33;
            padding: 12px;
            border-radius: 8px;
            margin-bottom: 20px;
            display: none;
        }
        .success {
            background: #efe;
            color: #3c3;
            padding: 12px;
            border-radius: 8px;
            margin-bottom: 20px;
            display: none;
        }
    </style>
</head>
<body>
    <div class="container">
        <h1>🔑 令牌查询</h1>
        <div class="error" id="error"></div>
        <div class="success" id="success"></div>
        <form id="loginForm">
            <div class="form-group">
                <label for="station">选择站点</label>
                <select id="station" required>
                    <option value="">请选择站点</option>
                </select>
            </div>
            <div class="form-group">
                <label for="token">输入令牌</label>
                <input type="password" id="token" placeholder="sk-xxxxxx" required>
            </div>
            <button type="submit" class="btn">登录查询</button>
        </form>
    </div>

    <script>
        const errorDiv = document.getElementById('error');
        const successDiv = document.getElementById('success');
        const stationSelect = document.getElementById('station');
        const loginForm = document.getElementById('loginForm');

        // 加载站点列表（需要后端提供接口）
        async function loadStations() {
            try {
                const resp = await fetch('/api/stations');
                const data = await resp.json();
                data.stations.forEach(s => {
                    const opt = document.createElement('option');
                    opt.value = s.id;
                    opt.textContent = s.name;
                    stationSelect.appendChild(opt);
                });
            } catch (err) {
                showError('加载站点失败');
            }
        }

        loginForm.addEventListener('submit', async (e) => {
            e.preventDefault();
            const stationID = stationSelect.value;
            const token = document.getElementById('token').value.trim();

            if (!stationID || !token) {
                showError('请填写完整信息');
                return;
            }

            try {
                const resp = await fetch('/api/login', {
                    method: 'POST',
                    headers: { 'Content-Type': 'application/json' },
                    body: JSON.stringify({ station_id: stationID, token })
                });

                if (!resp.ok) {
                    const text = await resp.text();
                    showError(text || '登录失败');
                    return;
                }

                const data = await resp.json();
                sessionStorage.setItem('token_id', data.token_id);
                sessionStorage.setItem('station_id', data.station_id);
                sessionStorage.setItem('token_name', data.token_name);

                showSuccess('登录成功，正在跳转...');
                setTimeout(() => {
                    window.location.href = '/dashboard.html';
                }, 1000);
            } catch (err) {
                showError('网络错误: ' + err.message);
            }
        });

        function showError(msg) {
            errorDiv.textContent = msg;
            errorDiv.style.display = 'block';
            successDiv.style.display = 'none';
        }

        function showSuccess(msg) {
            successDiv.textContent = msg;
            successDiv.style.display = 'block';
            errorDiv.style.display = 'none';
        }

        loadStations();
    </script>
</body>
</html>`
