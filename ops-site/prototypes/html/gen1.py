
import os

NAV = """
  <div class="sidebar">
    <div class="sidebar-logo">
      <div class="logo-icon">
        <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2"><polyline points="22 12 18 12 15 21 9 3 6 12 2 12"/></svg>
      </div>
      <div><div class="logo-text">运管平台</div><div class="logo-sub">Operations Center</div></div>
    </div>
    <nav class="nav-section">
      <a class="nav-item {a1}" href="报错大屏.html">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M10.29 3.86L1.82 18a2 2 0 001.71 3h16.94a2 2 0 001.71-3L13.71 3.86a2 2 0 00-3.42 0z"/><line x1="12" y1="9" x2="12" y2="13"/><line x1="12" y1="17" x2="12.01" y2="17"/></svg>
        报错大屏
      </a>
      <a class="nav-item {a2}" href="渠道管理.html">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="2" y="3" width="20" height="14" rx="2"/><line x1="8" y1="21" x2="16" y2="21"/><line x1="12" y1="17" x2="12" y2="21"/></svg>
        渠道管理
      </a>
      <a class="nav-item {a3}" href="令牌管理.html">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><rect x="3" y="11" width="18" height="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0110 0v4"/></svg>
        令牌管理
      </a>
      <a class="nav-item {a4}" href="模型测试.html">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><polyline points="16 18 22 12 16 6"/><polyline points="8 6 2 12 8 18"/></svg>
        模型测试
      </a>
      <a class="nav-item {a5}" href="号池入口.html">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><ellipse cx="12" cy="5" rx="9" ry="3"/><path d="M21 12c0 1.66-4 3-9 3s-9-1.34-9-3"/><path d="M3 5v14c0 1.66 4 3 9 3s9-1.34 9-3V5"/></svg>
        号池入口
      </a>
      <a class="nav-item {a6}" href="渠道余额监控.html">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><line x1="12" y1="1" x2="12" y2="23"/><path d="M17 5H9.5a3.5 3.5 0 000 7h5a3.5 3.5 0 010 7H6"/></svg>
        渠道余额监控
      </a>
    </nav>
  </div>
"""

CSS_BASE = """
*{margin:0;padding:0;box-sizing:border-box;}
body{font-family:"Noto Sans SC",sans-serif;background:#0f1729;color:#e2e8f0;min-height:100vh;display:flex;}
.sidebar{width:240px;min-height:100vh;background:#111827;border-right:1px solid #1e3a5f;position:fixed;left:0;top:0;bottom:0;z-index:100;display:flex;flex-direction:column;}
.sidebar-logo{padding:20px 24px;border-bottom:1px solid #1e3a5f;display:flex;align-items:center;gap:12px;}
.logo-icon{width:36px;height:36px;background:linear-gradient(135deg,#2563eb,#1d4ed8);border-radius:8px;display:flex;align-items:center;justify-content:center;}
.logo-text{font-size:15px;font-weight:600;color:#e2e8f0;}
.logo-sub{font-size:11px;color:#94a3b8;margin-top:2px;}
.nav-section{padding:16px 0;flex:1;}
.nav-item{display:flex;align-items:center;gap:12px;padding:12px 24px;cursor:pointer;transition:all 0.2s;color:#94a3b8;font-size:14px;font-weight:500;text-decoration:none;position:relative;}
.nav-item:hover{background:rgba(37,99,235,0.1);color:#e2e8f0;}
.nav-item.active{background:rgba(37,99,235,0.15);color:#60a5fa;}
.nav-item.active::before{content:"";position:absolute;left:0;top:0;bottom:0;width:3px;background:#2563eb;border-radius:0 2px 2px 0;}
.nav-icon{width:20px;height:20px;flex-shrink:0;}
.topbar{position:fixed;top:0;left:240px;right:0;height:60px;background:#111827;border-bottom:1px solid #1e3a5f;display:flex;align-items:center;justify-content:space-between;padding:0 24px;z-index:99;}
.topbar-title{font-size:16px;font-weight:600;color:#e2e8f0;}
.topbar-right{display:flex;align-items:center;gap:16px;}
.topbar-time{font-size:13px;color:#94a3b8;}
.main{margin-left:240px;margin-top:60px;padding:24px;min-height:calc(100vh - 60px);}
.stats-grid{display:grid;grid-template-columns:repeat(4,1fr);gap:16px;margin-bottom:24px;}
.stat-card{background:#162035;border:1px solid #1e3a5f;border-radius:12px;padding:20px;position:relative;overflow:hidden;transition:transform 0.2s,box-shadow 0.2s;}
.stat-card:hover{transform:translateY(-2px);box-shadow:0 8px 24px rgba(0,0,0,0.3);}
.stat-card::before{content:"";position:absolute;top:0;left:0;right:0;height:3px;}
.stat-card.red::before{background:linear-gradient(90deg,#ef4444,#dc2626);}
.stat-card.orange::before{background:linear-gradient(90deg,#f97316,#ea580c);}
.stat-card.yellow::before{background:linear-gradient(90deg,#eab308,#ca8a04);}
.stat-card.blue::before{background:linear-gradient(90deg,#2563eb,#1d4ed8);}
.stat-card.green::before{background:linear-gradient(90deg,#22c55e,#16a34a);}
.stat-label{font-size:13px;color:#94a3b8;margin-bottom:8px;}
.stat-value{font-size:32px;font-weight:700;line-height:1;}
.stat-card.red .stat-value{color:#ef4444;}
.stat-card.orange .stat-value{color:#f97316;}
.stat-card.yellow .stat-value{color:#eab308;}
.stat-card.blue .stat-value{color:#60a5fa;}
.stat-card.green .stat-value{color:#22c55e;}
.stat-trend{font-size:12px;color:#94a3b8;margin-top:8px;}
.filter-bar{background:#162035;border:1px solid #1e3a5f;border-radius:12px;padding:16px 20px;margin-bottom:20px;display:flex;align-items:center;gap:16px;flex-wrap:wrap;}
.filter-group{display:flex;align-items:center;gap:8px;}
.filter-label{font-size:13px;color:#94a3b8;white-space:nowrap;}
.btn-group{display:flex;gap:4px;}
.btn-filter{padding:6px 14px;border-radius:6px;border:1px solid #1e3a5f;background:transparent;color:#94a3b8;font-size:13px;cursor:pointer;transition:all 0.2s;font-family:"Noto Sans SC",sans-serif;}
.btn-filter:hover{border-color:#2563eb;color:#60a5fa;}
.btn-filter.active{background:#2563eb;border-color:#2563eb;color:#fff;}
.search-input{background:#0f1729;border:1px solid #1e3a5f;border-radius:6px;padding:6px 12px;color:#e2e8f0;font-size:13px;font-family:"Noto Sans SC",sans-serif;outline:none;transition:border-color 0.2s;width:180px;}
.search-input:focus{border-color:#2563eb;}
.search-input::placeholder{color:#4b5563;}
.btn-primary{padding:6px 16px;border-radius:6px;background:linear-gradient(135deg,#2563eb,#1d4ed8);border:none;color:#fff;font-size:13px;cursor:pointer;font-family:"Noto Sans SC",sans-serif;transition:opacity 0.2s;}
.btn-primary:hover{opacity:0.85;}
.btn-success{padding:6px 16px;border-radius:6px;background:linear-gradient(135deg,#059669,#047857);border:none;color:#fff;font-size:13px;cursor:pointer;font-family:"Noto Sans SC",sans-serif;transition:opacity 0.2s;}
.btn-success:hover{opacity:0.85;}
.btn-danger{padding:6px 16px;border-radius:6px;background:linear-gradient(135deg,#dc2626,#b91c1c);border:none;color:#fff;font-size:13px;cursor:pointer;font-family:"Noto Sans SC",sans-serif;transition:opacity 0.2s;}
.btn-danger:hover{opacity:0.85;}
.card{background:#162035;border:1px solid #1e3a5f;border-radius:12px;overflow:hidden;margin-bottom:20px;}
.card-header{padding:16px 20px;border-bottom:1px solid #1e3a5f;display:flex;align-items:center;justify-content:space-between;}
.card-title{font-size:14px;font-weight:600;color:#e2e8f0;}
.card-body{padding:20px;}
table{width:100%;border-collapse:collapse;}
thead tr{background:#0f1729;}
th{padding:12px 16px;text-align:left;font-size:12px;font-weight:500;color:#94a3b8;border-bottom:1px solid #1e3a5f;white-space:nowrap;}
td{padding:12px 16px;font-size:13px;color:#e2e8f0;border-bottom:1px solid rgba(30,58,95,0.5);}
tbody tr:hover{background:rgba(37,99,235,0.05);}
tbody tr:last-child td{border-bottom:none;}
.badge{display:inline-flex;align-items:center;padding:3px 10px;border-radius:20px;font-size:12px;font-weight:500;}
.badge-green{background:rgba(34,197,94,0.15);color:#4ade80;border:1px solid rgba(34,197,94,0.3);}
.badge-red{background:rgba(239,68,68,0.15);color:#f87171;border:1px solid rgba(239,68,68,0.3);}
.badge-orange{background:rgba(249,115,22,0.15);color:#fb923c;border:1px solid rgba(249,115,22,0.3);}
.badge-blue{background:rgba(37,99,235,0.15);color:#60a5fa;border:1px solid rgba(37,99,235,0.3);}
.badge-gray{background:rgba(148,163,184,0.15);color:#94a3b8;border:1px solid rgba(148,163,184,0.3);}
.btn-action{padding:4px 10px;border-radius:5px;border:1px solid #1e3a5f;background:transparent;color:#94a3b8;font-size:12px;cursor:pointer;transition:all 0.2s;font-family:"Noto Sans SC",sans-serif;margin-right:4px;}
.btn-action:hover{border-color:#2563eb;color:#60a5fa;}
.btn-action.danger:hover{border-color:#ef4444;color:#f87171;}
select.search-input{cursor:pointer;}
"""

# ============================================================
# PAGE 1: 报错大屏
# ============================================================
p1_nav = NAV.format(a1="active",a2="",a3="",a4="",a5="",a6="")

p1 = f"""<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>报错大屏 - 运管平台</title>
<link href="https://fonts.googleapis.com/css2?family=Noto+Sans+SC:wght@300;400;500;600;700&display=swap" rel="stylesheet">
<style>
{CSS_BASE}
.chart-legend{{display:flex;gap:16px;margin-bottom:12px;}}
.legend-item{{display:flex;align-items:center;gap:6px;font-size:12px;color:#94a3b8;}}
.legend-dot{{width:10px;height:10px;border-radius:2px;}}
</style>
</head>
<body>
{p1_nav}
<div class="topbar">
  <div class="topbar-title">报错大屏</div>
  <div class="topbar-right">
    <span class="topbar-time" id="clock"></span>
  </div>
</div>
<div class="main">
  <div class="stats-grid">
    <div class="stat-card red">
      <div class="stat-label">总报错数</div>
      <div class="stat-value">2,847</div>
      <div class="stat-trend">↑ 较昨日 +12.3%</div>
    </div>
    <div class="stat-card orange">
      <div class="stat-label">今日报错</div>
      <div class="stat-value">156</div>
      <div class="stat-trend">↑ 较昨日 +8.3%</div>
    </div>
    <div class="stat-card yellow">
      <div class="stat-label">5分钟内报错</div>
      <div class="stat-value">23</div>
      <div class="stat-trend">实时监控中</div>
    </div>
    <div class="stat-card blue">
      <div class="stat-label">异常渠道数</div>
      <div class="stat-value">8</div>
      <div class="stat-trend">需要关注</div>
    </div>
  </div>

  <div class="filter-bar">
    <div class="filter-group">
      <span class="filter-label">时间：</span>
      <div class="btn-group" id="timeGroup">
        <button class="btn-filter active" onclick="setActive(this,'timeGroup')">今日</button>
        <button class="btn-filter" onclick="setActive(this,'timeGroup')">近7天</button>
        <button class="btn-filter" onclick="setActive(this,'timeGroup')">近30天</button>
        <button class="btn-filter" onclick="setActive(this,'timeGroup')">自定义</button>
      </div>
    </div>
    <div class="filter-group">
      <span class="filter-label">错误码：</span>
      <div class="btn-group" id="errGroup">
        <button class="btn-filter active" onclick="setActive(this,'errGroup')">全部</button>
        <button class="btn-filter" onclick="setActive(this,'errGroup')">502</button>
        <button class="btn-filter" onclick="setActive(this,'errGroup')">503</button>
      </div>
    </div>
    <div class="filter-group">
      <span class="filter-label">渠道：</span>
      <input class="search-input" type="text" placeholder="搜索渠道名称...">
    </div>
    <button class="btn-success" style="margin-left:auto;">导出 Excel</button>
  </div>

  <div class="card">
    <div class="card-header">
      <span class="card-title">近7天报错趋势</span>
      <div class="chart-legend">
        <div class="legend-item"><div class="legend-dot" style="background:#2563eb;"></div>502错误</div>
        <div class="legend-item"><div class="legend-dot" style="background:#ef4444;"></div>503错误</div>
      </div>
    </div>
    <div class="card-body">
      <svg width="100%" height="220" viewBox="0 0 800 220" preserveAspectRatio="xMidYMid meet">
        <defs>
          <linearGradient id="g502" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color="#2563eb" stop-opacity="0.3"/><stop offset="100%" stop-color="#2563eb" stop-opacity="0"/></linearGradient>
          <linearGradient id="g503" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color="#ef4444" stop-opacity="0.3"/><stop offset="100%" stop-color="#ef4444" stop-opacity="0"/></linearGradient>
        </defs>
        <!-- Y轴网格线 -->
        <line x1="60" y1="20" x2="60" y2="180" stroke="#1e3a5f" stroke-width="1"/>
        <line x1="60" y1="20" x2="780" y2="20" stroke="#1e3a5f" stroke-width="0.5" stroke-dasharray="4,4"/>
        <line x1="60" y1="60" x2="780" y2="60" stroke="#1e3a5f" stroke-width="0.5" stroke-dasharray="4,4"/>
        <line x1="60" y1="100" x2="780" y2="100" stroke="#1e3a5f" stroke-width="0.5" stroke-dasharray="4,4"/>
        <line x1="60" y1="140" x2="780" y2="140" stroke="#1e3a5f" stroke-width="0.5" stroke-dasharray="4,4"/>
        <line x1="60" y1="180" x2="780" y2="180" stroke="#1e3a5f" stroke-width="1"/>
        <!-- Y轴标签 -->
        <text x="50" y="24" fill="#94a3b8" font-size="11" text-anchor="end">400</text>
        <text x="50" y="64" fill="#94a3b8" font-size="11" text-anchor="end">300</text>
        <text x="50" y="104" fill="#94a3b8" font-size="11" text-anchor="end">200</text>
        <text x="50" y="144" fill="#94a3b8" font-size="11" text-anchor="end">100</text>
        <text x="50" y="184" fill="#94a3b8" font-size="11" text-anchor="end">0</text>
        <!-- 数据：7天，502柱，503柱 -->
        <!-- 每组宽度 (780-60)/7=102.8, 柱宽20, 间距4 -->
        <!-- 5/16 → 502:320,503:180 | 5/17 → 502:280,503:210 | 5/18 → 502:350,503:160 | 5/19 → 502:240,503:190 | 5/20 → 502:310,503:220 | 5/21 → 502:290,503:170 | 5/22 → 502:260,503:156 -->
        <!-- 高度比例: val/400*160 -->
        <g>
          <!-- 5/16 x=60+51=111 -->
          <rect x="90" y="52" width="22" height="128" fill="#2563eb" rx="3" opacity="0.85"/>
          <rect x="114" y="108" width="22" height="72" fill="#ef4444" rx="3" opacity="0.85"/>
          <text x="113" y="198" fill="#94a3b8" font-size="11" text-anchor="middle">5/16</text>
        </g>
        <g>
          <rect x="193" y="68" width="22" height="112" fill="#2563eb" rx="3" opacity="0.85"/>
          <rect x="217" y="96" width="22" height="84" fill="#ef4444" rx="3" opacity="0.85"/>
          <text x="216" y="198" fill="#94a3b8" font-size="11" text-anchor="middle">5/17</text>
        </g>
        <g>
          <rect x="296" y="40" width="22" height="140" fill="#2563eb" rx="3" opacity="0.85"/>
          <rect x="320" y="116" width="22" height="64" fill="#ef4444" rx="3" opacity="0.85"/>
          <text x="319" y="198" fill="#94a3b8" font-size="11" text-anchor="middle">5/18</text>
        </g>
        <g>
          <rect x="399" y="84" width="22" height="96" fill="#2563eb" rx="3" opacity="0.85"/>
          <rect x="423" y="104" width="22" height="76" fill="#ef4444" rx="3" opacity="0.85"/>
          <text x="422" y="198" fill="#94a3b8" font-size="11" text-anchor="middle">5/19</text>
        </g>
        <g>
          <rect x="502" y="56" width="22" height="124" fill="#2563eb" rx="3" opacity="0.85"/>
          <rect x="526" y="92" width="22" height="88" fill="#ef4444" rx="3" opacity="0.85"/>
          <text x="525" y="198" fill="#94a3b8" font-size="11" text-anchor="middle">5/20</text>
        </g>
        <g>
          <rect x="605" y="64" width="22" height="116" fill="#2563eb" rx="3" opacity="0.85"/>
          <rect x="629" y="112" width="22" height="68" fill="#ef4444" rx="3" opacity="0.85"/>
          <text x="628" y="198" fill="#94a3b8" font-size="11" text-anchor="middle">5/21</text>
        </g>
        <g>
          <rect x="708" y="76" width="22" height="104" fill="#2563eb" rx="3" opacity="0.85"/>
          <rect x="732" y="118" width="22" height="62" fill="#ef4444" rx="3" opacity="0.85"/>
          <text x="731" y="198" fill="#94a3b8" font-size="11" text-anchor="middle">5/22</text>
        </g>
      </svg>
    </div>
  </div>

  <div class="card">
    <div class="card-header">
      <span class="card-title">报错明细列表</span>
    </div>
    <table>
      <thead>
        <tr>
          <th>序号</th><th>渠道号</th><th>渠道名称</th><th>错误码</th><th>报错个数</th><th>最新报错时间</th><th>操作</th>
        </tr>
      </thead>
      <tbody>
        <tr><td>1</td><td>CH-0021</td><td>OpenAI官方渠道</td><td><span class="badge badge-red">503</span></td><td><strong style="color:#ef4444;">487</strong></td><td>2026-05-22 14:32:18</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
        <tr><td>2</td><td>CH-0035</td><td>Azure OpenAI</td><td><span class="badge badge-blue">502</span></td><td><strong style="color:#f97316;">356</strong></td><td>2026-05-22 14:28:45</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
        <tr><td>3</td><td>CH-0012</td><td>Claude API渠道</td><td><span class="badge badge-red">503</span></td><td><strong style="color:#f97316;">298</strong></td><td>2026-05-22 14:25:11</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
        <tr><td>4</td><td>CH-0048</td><td>Gemini Pro渠道</td><td><span class="badge badge-blue">502</span></td><td><strong>245</strong></td><td>2026-05-22 14:20:33</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
        <tr><td>5</td><td>CH-0067</td><td>国内代理渠道A</td><td><span class="badge badge-red">503</span></td><td><strong>213</strong></td><td>2026-05-22 14:18:07</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
        <tr><td>6</td><td>CH-0033</td><td>GPT-4渠道备用</td><td><span class="badge badge-blue">502</span></td><td><strong>187</strong></td><td>2026-05-22 14:15:52</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
        <tr><td>7</td><td>CH-0019</td><td>混合模型渠道</td><td><span class="badge badge-red">503</span></td><td><strong>156</strong></td><td>2026-05-22 14:12:30</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
        <tr><td>8</td><td>CH-0054</td><td>企业专属渠道</td><td><span class="badge badge-blue">502</span></td><td><strong>134</strong></td><td>2026-05-22 14:08:19</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
        <tr><td>9</td><td>CH-0072</td><td>测试环境渠道</td><td><span class="badge badge-red">503</span></td><td><strong>98</strong></td><td>2026-05-22 14:05:44</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
        <tr><td>10</td><td>CH-0008</td><td>低优先级渠道</td><td><span class="badge badge-blue">502</span></td><td><strong>73</strong></td><td>2026-05-22 14:01:22</td><td><button class="btn-action">查看详情</button><button class="btn-action">查看日志</button></td></tr>
      </tbody>
    </table>
  </div>
</div>
<script>
function setActive(btn, groupId) {{
  document.getElementById(groupId).querySelectorAll('.btn-filter').forEach(b => b.classList.remove('active'));
  btn.classList.add('active');
}}
function updateClock() {{
  const now = new Date();
  document.getElementById('clock').textContent = now.toLocaleString('zh-CN');
}}
updateClock();
setInterval(updateClock, 1000);
</script>
</body>
</html>"""

with open('F:/\u539f\u578b/\u8fd0\u7ba1\u5e73\u53f0/html/\u62a5\u9519\u5927\u5c4f.html', 'w', encoding='utf-8') as f:
    f.write(p1)
print('p1 ok', len(p1))
