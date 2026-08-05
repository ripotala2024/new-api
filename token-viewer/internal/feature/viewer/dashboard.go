// Package viewer 实现 Dashboard 页面。
package viewer

import "net/http"

// serveDashboard 返回 Dashboard HTML。
func (f *Feature) serveDashboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(dashboardHTML))
}

const dashboardHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>令牌查询 - 控制台</title>
    <style>
        * { margin: 0; padding: 0; box-sizing: border-box; }
        body {
            font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
            background: #f5f7fa;
            min-height: 100vh;
        }
        .header {
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
            color: white;
            padding: 20px 40px;
            box-shadow: 0 2px 8px rgba(0,0,0,0.1);
        }
        .header h1 {
            font-size: 24px;
            margin-bottom: 8px;
        }
        .header p {
            opacity: 0.9;
            font-size: 14px;
        }
        .container {
            max-width: 1200px;
            margin: 30px auto;
            padding: 0 20px;
        }
        .card {
            background: white;
            border-radius: 12px;
            box-shadow: 0 2px 8px rgba(0,0,0,0.08);
            padding: 30px;
            margin-bottom: 20px;
        }
        .card h2 {
            font-size: 20px;
            color: #333;
            margin-bottom: 20px;
            padding-bottom: 12px;
            border-bottom: 2px solid #f0f0f0;
        }
        .stats {
            display: grid;
            grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
            gap: 20px;
            margin-bottom: 20px;
        }
        .stat-item {
            background: linear-gradient(135deg, #667eea15 0%, #764ba215 100%);
            padding: 20px;
            border-radius: 8px;
            border-left: 4px solid #667eea;
        }
        .stat-label {
            font-size: 13px;
            color: #666;
            margin-bottom: 8px;
        }
        .stat-value {
            font-size: 28px;
            font-weight: 600;
            color: #333;
        }
        .stat-unit {
            font-size: 14px;
            color: #999;
            margin-left: 4px;
        }
        table {
            width: 100%;
            border-collapse: collapse;
        }
        th, td {
            text-align: left;
            padding: 12px;
            border-bottom: 1px solid #f0f0f0;
        }
        th {
            background: #f8f9fa;
            font-weight: 600;
            color: #555;
            font-size: 13px;
        }
        td {
            font-size: 14px;
            color: #333;
        }
        .badge {
            display: inline-block;
            padding: 4px 10px;
            border-radius: 12px;
            font-size: 12px;
            font-weight: 500;
        }
        .badge-success { background: #d4edda; color: #155724; }
        .badge-error { background: #f8d7da; color: #721c24; }
        .badge-consume { background: #fff3cd; color: #856404; }
        .loading {
            text-align: center;
            padding: 40px;
            color: #999;
        }
        .btn-logout {
            background: rgba(255,255,255,0.2);
            color: white;
            border: 1px solid rgba(255,255,255,0.3);
            padding: 8px 16px;
            border-radius: 6px;
            cursor: pointer;
            font-size: 14px;
            transition: all 0.3s;
            float: right;
        }
        .btn-logout:hover {
            background: rgba(255,255,255,0.3);
        }
        .pagination {
            display: flex;
            justify-content: center;
            gap: 10px;
            margin-top: 20px;
        }
        .page-btn {
            padding: 8px 16px;
            border: 1px solid #ddd;
            background: white;
            border-radius: 6px;
            cursor: pointer;
            transition: all 0.3s;
        }
        .page-btn:hover {
            background: #f5f7fa;
        }
        .page-btn.active {
            background: #667eea;
            color: white;
            border-color: #667eea;
        }
    </style>
</head>
<body>
    <div class="header">
        <button class="btn-logout" onclick="logout()">退出登录</button>
        <h1>🔑 令牌控制台</h1>
        <p id="tokenName">加载中...</p>
    </div>

    <div class="container">
        <div class="card">
            <h2>令牌信息</h2>
            <div class="stats" id="stats">
                <div class="loading">加载中...</div>
            </div>
        </div>

        <div class="card">
            <h2>使用日志</h2>
            <div id="logsTable">
                <div class="loading">加载中...</div>
            </div>
            <div class="pagination" id="pagination"></div>
        </div>
    </div>

    <script>
        const tokenID = sessionStorage.getItem('token_id');
        const stationID = sessionStorage.getItem('station_id');
        const tokenName = sessionStorage.getItem('token_name');

        if (!tokenID || !stationID) {
            alert('未登录，请先登录');
            window.location.href = '/';
        }

        document.getElementById('tokenName').textContent = '令牌：' + tokenName;

        let currentPage = 1;

        async function loadTokenInfo() {
            try {
                const resp = await fetch('/api/token/info?station_id=' + stationID + '&token_id=' + tokenID);
                if (!resp.ok) throw new Error('加载失败');
                const data = await resp.json();

                const statusText = {
                    1: '正常',
                    2: '已禁用',
                    3: '已过期',
                    4: '已耗尽'
                }[data.status] || '未知';

                const statusClass = data.status === 1 ? 'badge-success' : 'badge-error';

                document.getElementById('stats').innerHTML = \`
                    <div class="stat-item">
                        <div class="stat-label">状态</div>
                        <div class="stat-value">
                            <span class="badge \${statusClass}">\${statusText}</span>
                        </div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">剩余额度</div>
                        <div class="stat-value">
                            \${data.remain_display.toFixed(4)}
                            <span class="stat-unit">\${data.currency_symbol}</span>
                        </div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">已用额度</div>
                        <div class="stat-value">
                            \${data.used_display.toFixed(4)}
                            <span class="stat-unit">\${data.currency_symbol}</span>
                        </div>
                    </div>
                    <div class="stat-item">
                        <div class="stat-label">创建时间</div>
                        <div class="stat-value" style="font-size: 16px;">
                            \${new Date(data.created_time * 1000).toLocaleString('zh-CN')}
                        </div>
                    </div>
                \`;
            } catch (err) {
                document.getElementById('stats').innerHTML = '<div class="loading">加载失败: ' + err.message + '</div>';
            }
        }

        async function loadLogs(page = 1) {
            currentPage = page;
            try {
                const resp = await fetch(\`/api/token/logs?station_id=\${stationID}&token_id=\${tokenID}&page=\${page}&page_size=20\`);
                if (!resp.ok) throw new Error('加载失败');
                const data = await resp.json();

                if (data.logs.length === 0) {
                    document.getElementById('logsTable').innerHTML = '<div class="loading">暂无日志</div>';
                    return;
                }

                const typeText = {
                    1: '充值',
                    2: '消费',
                    3: '管理',
                    4: '系统',
                    5: '错误'
                };

                const typeClass = {
                    1: 'badge-success',
                    2: 'badge-consume',
                    5: 'badge-error'
                };

                let html = '<table><thead><tr>';
                html += '<th>时间</th><th>类型</th><th>模型</th><th>额度</th><th>输入 Token</th><th>输出 Token</th><th>耗时(s)</th><th>内容</th>';
                html += '</tr></thead><tbody>';

                data.logs.forEach(log => {
                    const time = new Date(log.created_at * 1000).toLocaleString('zh-CN');
                    const type = typeText[log.type] || '未知';
                    const typeTag = typeClass[log.type] || '';
                    const content = log.content.length > 50 ? log.content.substring(0, 50) + '...' : log.content;

                    html += '<tr>';
                    html += \`<td>\${time}</td>\`;
                    html += \`<td><span class="badge \${typeTag}">\${type}</span></td>\`;
                    html += \`<td>\${log.model_name || '-'}</td>\`;
                    html += \`<td>\${log.quota}</td>\`;
                    html += \`<td>\${log.prompt_tokens}</td>\`;
                    html += \`<td>\${log.completion_tokens}</td>\`;
                    html += \`<td>\${log.use_time}</td>\`;
                    html += \`<td>\${content || '-'}</td>\`;
                    html += '</tr>';
                });

                html += '</tbody></table>';
                document.getElementById('logsTable').innerHTML = html;

                // 分页
                const totalPages = Math.ceil(data.total / 20);
                let paginationHTML = '';
                if (page > 1) {
                    paginationHTML += \`<button class="page-btn" onclick="loadLogs(\${page - 1})">上一页</button>\`;
                }
                paginationHTML += \`<span class="page-btn active">第 \${page} 页</span>\`;
                if (page < totalPages) {
                    paginationHTML += \`<button class="page-btn" onclick="loadLogs(\${page + 1})">下一页</button>\`;
                }
                document.getElementById('pagination').innerHTML = paginationHTML;

            } catch (err) {
                document.getElementById('logsTable').innerHTML = '<div class="loading">加载失败: ' + err.message + '</div>';
            }
        }

        function logout() {
            sessionStorage.clear();
            window.location.href = '/';
        }

        loadTokenInfo();
        loadLogs();
        setInterval(loadTokenInfo, 30000); // 每 30 秒刷新令牌信息
    </script>
</body>
</html>`
