# SQL 执行白名单一行一 IP + 每行备注 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use /aib:superpowers-subagent-driven-development (recommended) or superpowers-executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** ops-site 数据源运营页的「SQL 执行 IP 白名单」改为一行一 IP + 每行可写备注；备注存 ops-site 本地库，主站零改动。

**Architecture:** 主站 option `SqlExecGlobalAllowedIPs` 仍是纯 IP/CIDR 逗号串（IP 唯一权威源）。备注存 ops-site 本地新表 `ds_sqlexec_ip_notes`，按 `(station_id, ip)` 挂。读路径以主站 IP 为准 join 本地备注返回 `entries`；写路径拆分为「纯 IP 推主站 + 备注 upsert/删除消失项」。前端弹窗从单 textarea 改为表格 + 二级小弹窗增改。

**Tech Stack:** Go 1.22（`database/sql` 裸 SQL、glebarez/go-sqlite 纯 Go 驱动、testify）、原生 HTML/JS（无框架，operate.html 内联脚本）。

## Global Constraints

- 主站（`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api`）**零改动**：不改 `SqlExecGlobalAllowedIPs` 存储格式、不改主站解析、不改中间件。
- 主站字段绝不写入备注，避免污染 `parseSqlExecCsvList`。
- 备注存 ops-site 本地 `datasourcestore`（`datasource.db`，ns=`datasource`），走幂等 `CREATE TABLE IF NOT EXISTS` 迁移。
- 一致性规则：主站 IP 为权威源，备注 join；主站有本地无备注则 note 空；本地有主站无的备注视为孤儿，不渲染。
- JSON：ops-site 包内沿用现有 `encoding/json`（本包 handler 已直接 import，非主站业务码，保持一致）。
- 测试：新增/重写 Go 测试用 `testify/require`（setup/致命断言）+ `testify/assert`（值检查）；显式初始化内存库与 fake 上游。
- 连通性/发包测试功能**不做**（物理约束下无意义）。
- 站点 id 为 TEXT。工作目录：`/Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site`。

## File Structure

- `internal/shell/datasourcestore/store.go` — 新增表 DDL + 三个备注读写方法（`ListIPNotes` / `UpsertIPNotes` / 复用删除逻辑）。
- `internal/shell/datasourcestore/store_test.go` — 备注表 CRUD + upsert/删除消失项回归测试。
- `internal/feature/datasource/operate_handler.go` — `SqlExecStatus` 读路径 join 备注；`SqlExecWhitelist` 写路径拆分。
- `internal/feature/datasource/operate_handler_test.go` — 读写路径 handler 测试（fake 上游 client）。
- `internal/feature/datasource/ui/operate.html` — 白名单弹窗改表格 + 二级小弹窗。

---

### Task 1: 本地备注表与 store 读写方法

**Files:**
- Modify: `internal/shell/datasourcestore/store.go`（`Migrations()` 追加 DDL；文件末尾追加方法）
- Test: `internal/shell/datasourcestore/store_test.go`

**Interfaces:**
- Produces:
  - `type IPNote struct { IP string; Note string }`
  - `func (s *Store) ListIPNotes(stationID string) (map[string]string, error)` — 返回该站点 `ip -> note` 映射；无行返回空 map。
  - `func (s *Store) ReplaceIPNotes(stationID string, notes []IPNote) error` — 事务内：删该 stationID 全部备注行，再插入 notes 中 note 非空的行（note 为空不存，等价删除）。

- [ ] **Step 1: 追加建表 DDL**

在 `store.go` 的 `Migrations()` 返回切片末尾（最后一个 DDL 字符串后，`}` 前）追加：

```go
		`CREATE TABLE IF NOT EXISTS ds_sqlexec_ip_notes (
			station_id  TEXT    NOT NULL,
			ip          TEXT    NOT NULL,
			note        TEXT    NOT NULL DEFAULT '',
			updated_at  INTEGER NOT NULL,
			PRIMARY KEY (station_id, ip)
		)`,
```

- [ ] **Step 2: 追加 IPNote 类型与两个方法**

在 `store.go` 文件末尾追加：

```go
// IPNote 是某站点白名单中一条 IP 的备注（ip 为纯 IP/CIDR，note 可空）。
type IPNote struct {
	IP   string
	Note string
}

// ListIPNotes 返回 stationID 下 ip->note 映射；无备注返回空 map（非 nil）。
func (s *Store) ListIPNotes(stationID string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT ip, note FROM ds_sqlexec_ip_notes WHERE station_id=?`, stationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var ip, note string
		if err := rows.Scan(&ip, &note); err != nil {
			return nil, err
		}
		out[ip] = note
	}
	return out, rows.Err()
}

// ReplaceIPNotes 全量替换 stationID 的备注集合：事务内先删旧行，再插入 note 非空项。
// note 为空的条目不落库（等价于删除该 IP 的备注）。
func (s *Store) ReplaceIPNotes(stationID string, notes []IPNote) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM ds_sqlexec_ip_notes WHERE station_id=?`, stationID); err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, n := range notes {
		if n.IP == "" || n.Note == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO ds_sqlexec_ip_notes (station_id,ip,note,updated_at)
			VALUES (?,?,?,?)`, stationID, n.IP, n.Note, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
```

- [ ] **Step 3: 写失败测试（备注表 CRUD + 全量替换语义）**

在 `store_test.go` 末尾追加：

```go
func TestIPNotes_ReplaceAndList(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.ReplaceIPNotes("cn", []IPNote{
		{IP: "1.2.3.0/24", Note: "办公室"},
		{IP: "10.0.0.1", Note: "跳板机"},
		{IP: "8.8.8.8", Note: ""}, // 空 note 不落库
	}))
	got, err := s.ListIPNotes("cn")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"1.2.3.0/24": "办公室", "10.0.0.1": "跳板机"}, got)
}

func TestIPNotes_ReplaceOverwritesAndDropsMissing(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.ReplaceIPNotes("cn", []IPNote{{IP: "1.1.1.1", Note: "旧"}, {IP: "2.2.2.2", Note: "留"}}))
	// 二次替换：1.1.1.1 改备注，2.2.2.2 消失（应被删），新增 3.3.3.3
	require.NoError(t, s.ReplaceIPNotes("cn", []IPNote{{IP: "1.1.1.1", Note: "新"}, {IP: "3.3.3.3", Note: "加"}}))
	got, err := s.ListIPNotes("cn")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"1.1.1.1": "新", "3.3.3.3": "加"}, got)
}

func TestIPNotes_ScopedByStation(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.ReplaceIPNotes("cn", []IPNote{{IP: "1.1.1.1", Note: "cn备注"}}))
	require.NoError(t, s.ReplaceIPNotes("us", []IPNote{{IP: "1.1.1.1", Note: "us备注"}}))
	cn, err := s.ListIPNotes("cn")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"1.1.1.1": "cn备注"}, cn)
	us, err := s.ListIPNotes("us")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"1.1.1.1": "us备注"}, us)
}

func TestIPNotes_ListEmptyReturnsEmptyMap(t *testing.T) {
	s := newTestStore(t)
	got, err := s.ListIPNotes("nobody")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{}, got)
}
```

- [ ] **Step 4: 运行测试确认失败**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site && go test ./internal/shell/datasourcestore/ -run TestIPNotes -v`
Expected: 编译失败或 FAIL（`ReplaceIPNotes`/`ListIPNotes`/`IPNote` 未定义）。

- [ ] **Step 5: 已在 Step 1-2 实现，运行测试确认通过**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site && go test ./internal/shell/datasourcestore/ -run TestIPNotes -v`
Expected: PASS（4 个用例全绿）。

- [ ] **Step 6: 全包回归 + 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test ./internal/shell/datasourcestore/
git add internal/shell/datasourcestore/store.go internal/shell/datasourcestore/store_test.go
git commit -m "feat(ops-site): 白名单IP备注本地表 ds_sqlexec_ip_notes 与读写方法"
```

---

### Task 2: 后端读路径 join 备注（SqlExecStatus 增强）

**Files:**
- Modify: `internal/feature/datasource/operate_handler.go`（`SqlExecStatus`，约 182-206 行；新增一个切分辅助）
- Test: `internal/feature/datasource/operate_handler_test.go`

**Interfaces:**
- Consumes: `Store.ListIPNotes(stationID) (map[string]string, error)`（Task 1）。
- Produces: `SqlExecStatus` 响应新增 `entries` 字段：`[]map[string]any{{"ip":..,"note":..}}`，顺序与主站 whitelist 串一致；同时保留原 `whitelist` 串字段。

- [ ] **Step 1: 新增 IP 串切分辅助**

在 `operate_handler.go` 末尾（`maskSK` 之后）追加。逻辑：按逗号切分、trim、丢空项，保持原顺序、去重（同一 IP 只出现一次，保留首次）：

```go
// splitWhitelistIPs 把主站白名单串按逗号切分为有序、去重、非空的 IP/CIDR 列表。
func splitWhitelistIPs(csv string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, p := range strings.Split(csv, ",") {
		if p = strings.TrimSpace(p); p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
```

- [ ] **Step 2: 改 SqlExecStatus 组装 entries**

把 `SqlExecStatus` 中成功回写的那段（当前 `writeJSON(w, http.StatusOK, map[string]any{"available": true, "enabled":..., "whitelist_empty":..., "whitelist":...})`）替换为：先读本地备注、组装 entries，再回写：

```go
	notes, nerr := h.store.ListIPNotes(id)
	if nerr != nil {
		notes = map[string]string{} // 备注读失败降级为无备注，不阻断白名单展示
	}
	ips := splitWhitelistIPs(st.Whitelist)
	entries := make([]map[string]any, 0, len(ips))
	for _, ip := range ips {
		entries = append(entries, map[string]any{"ip": ip, "note": notes[ip]})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available":       true,
		"enabled":         st.Enabled,
		"whitelist_empty": st.WhitelistEmpty,
		"whitelist":       st.Whitelist,
		"entries":         entries,
	})
```

- [ ] **Step 3: 写失败测试（读路径 join）**

`operate_handler_test.go` 依赖一个 fake 上游 client 才能测 `SqlExecStatus`。但现有 handler 直接 `h.clientForStation` 走真实 `upstream.NewClient`，无法注入 fake。**因此本任务的读路径 join 逻辑用纯函数 `splitWhitelistIPs` + `ListIPNotes` 直接测**，验证组装规则：

```go
func TestSplitWhitelistIPs_OrderDedupTrim(t *testing.T) {
	assert.Equal(t, []string{"1.1.1.1", "2.2.2.0/24"},
		splitWhitelistIPs(" 1.1.1.1 , 2.2.2.0/24 ,1.1.1.1, "))
	assert.Empty(t, splitWhitelistIPs(""))
	assert.Empty(t, splitWhitelistIPs("  ,  "))
}

func TestSqlExecEntriesJoin(t *testing.T) {
	store := newDSStore(t)
	require.NoError(t, store.ReplaceIPNotes("cn", []datasourcestore.IPNote{
		{IP: "1.1.1.1", Note: "办公室"},
		{IP: "9.9.9.9", Note: "孤儿"}, // 主站已无 => 不应出现在 entries
	}))
	// 模拟读路径 join：主站串 = 1.1.1.1,2.2.2.2（2.2.2.2 主站有本地无备注）
	notes, err := store.ListIPNotes("cn")
	require.NoError(t, err)
	ips := splitWhitelistIPs("1.1.1.1,2.2.2.2")
	entries := make([]map[string]any, 0, len(ips))
	for _, ip := range ips {
		entries = append(entries, map[string]any{"ip": ip, "note": notes[ip]})
	}
	assert.Equal(t, []map[string]any{
		{"ip": "1.1.1.1", "note": "办公室"},
		{"ip": "2.2.2.2", "note": ""},
	}, entries)
}
```

- [ ] **Step 4: 运行测试**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site && go test ./internal/feature/datasource/ -run 'TestSplitWhitelistIPs|TestSqlExecEntriesJoin' -v`
Expected: 先 FAIL（`splitWhitelistIPs` 未定义），实现后 PASS。

- [ ] **Step 5: 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go test ./internal/feature/datasource/
git add internal/feature/datasource/operate_handler.go internal/feature/datasource/operate_handler_test.go
git commit -m "feat(ops-site): SqlExecStatus 读路径 join 本地IP备注返回 entries"
```

---

### Task 3: 后端写路径拆分（SqlExecWhitelist 增强）

**Files:**
- Modify: `internal/feature/datasource/operate_handler.go`（`sqlExecWhitelistRequest` 结构约 249-253 行；`SqlExecWhitelist` 约 255-289 行）
- Test: `internal/feature/datasource/operate_handler_test.go`

**Interfaces:**
- Consumes: `Store.ReplaceIPNotes(stationID, []IPNote)`（Task 1）；`splitWhitelistIPs`（Task 2）。
- Produces: `POST /api/operate/sql-exec/whitelist` 接受 `entries` 数组；响应沿用 Task 2 的 `entries` 结构。
- 新增纯函数 `func entriesToCSVAndNotes(entries []wlEntry) (csv string, notes []datasourcestore.IPNote)`。

- [ ] **Step 1: 扩展请求结构 + 新增 entry 类型**

把现有 `sqlExecWhitelistRequest` 替换为（保留旧 `Whitelist` 字段做回退）：

```go
// wlEntry 是白名单一行：ip 为纯 IP/CIDR，note 可空。
type wlEntry struct {
	IP   string `json:"ip"`
	Note string `json:"note"`
}

// sqlExecWhitelistRequest 是 POST /api/operate/sql-exec/whitelist 请求体。
// 优先用 entries；entries 缺省时回退解析旧 whitelist 逗号串（兼容老前端缓存）。
type sqlExecWhitelistRequest struct {
	ID        string    `json:"id"`
	Entries   []wlEntry `json:"entries"`
	Whitelist string    `json:"whitelist"` // 回退：逗号分隔 CIDR/裸 IP
}
```

- [ ] **Step 2: 新增 entriesToCSVAndNotes 纯函数**

在 `operate_handler.go` 末尾追加。规则：按 entry 顺序 trim IP、丢空 IP、去重（首次保留）；csv 为去重后 IP 逗号串；notes 收集 IP 非空且 note 非空的条目：

```go
// entriesToCSVAndNotes 把白名单条目拆成推主站的纯 IP 串与存本地的备注列表。
// IP trim 后为空则整条丢弃；IP 去重（保留首次）；note 由 ReplaceIPNotes 决定空值不落库。
func entriesToCSVAndNotes(entries []wlEntry) (string, []datasourcestore.IPNote) {
	seen := map[string]bool{}
	ips := []string{}
	notes := []datasourcestore.IPNote{}
	for _, e := range entries {
		ip := strings.TrimSpace(e.IP)
		if ip == "" || seen[ip] {
			continue
		}
		seen[ip] = true
		ips = append(ips, ip)
		notes = append(notes, datasourcestore.IPNote{IP: ip, Note: strings.TrimSpace(e.Note)})
	}
	return strings.Join(ips, ","), notes
}
```

- [ ] **Step 3: 改 SqlExecWhitelist 主体**

把 `SqlExecWhitelist` 中「规整 csv → 取 client → SetSqlExecWhitelist → 回读」那段改为：先算 csv/notes（entries 优先，回退旧串），推主站成功后写本地备注，最后回读并组装 entries 返回。替换 `csv := normalizeCSVList(req.Whitelist)` 起到函数结尾的逻辑为：

```go
	var csv string
	var notes []datasourcestore.IPNote
	if len(req.Entries) > 0 {
		csv, notes = entriesToCSVAndNotes(req.Entries)
	} else {
		// 回退：老前端只传 whitelist 串，无备注
		csv = normalizeCSVList(req.Whitelist)
		for _, ip := range splitWhitelistIPs(csv) {
			notes = append(notes, datasourcestore.IPNote{IP: ip, Note: ""})
		}
	}
	client, err, code := h.clientForStation(req.ID)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": err.Error()})
		return
	}
	if err := client.SetSqlExecWhitelist(r.Context(), csv); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	// 主站已落地，写本地备注失败仅告警不回滚（IP 是权威源，备注可后补）
	noteMsg := ""
	if nerr := h.store.ReplaceIPNotes(strings.TrimSpace(req.ID), notes); nerr != nil {
		noteMsg = "（备注保存失败：" + nerr.Error() + "）"
	}
	st, err := client.GetSqlExecStatus(r.Context())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "whitelist": csv, "message": "已保存（状态回读失败：" + err.Error() + "）" + noteMsg})
		return
	}
	stored, _ := h.store.ListIPNotes(strings.TrimSpace(req.ID))
	ips := splitWhitelistIPs(st.Whitelist)
	entries := make([]map[string]any, 0, len(ips))
	for _, ip := range ips {
		entries = append(entries, map[string]any{"ip": ip, "note": stored[ip]})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"enabled":         st.Enabled,
		"whitelist_empty": st.WhitelistEmpty,
		"whitelist":       st.Whitelist,
		"entries":         entries,
		"message":         "已保存" + noteMsg,
	})
```

- [ ] **Step 4: 写失败测试（拆分纯函数）**

`entriesToCSVAndNotes` 是纯函数，直接表测其拆分/去重/trim 语义（写本地 upsert 已在 Task 1 覆盖）：

```go
func TestEntriesToCSVAndNotes(t *testing.T) {
	csv, notes := entriesToCSVAndNotes([]wlEntry{
		{IP: " 1.1.1.1 ", Note: " 办公室 "},
		{IP: "2.2.2.0/24", Note: ""},
		{IP: "1.1.1.1", Note: "重复应丢"}, // 去重：保留首次
		{IP: "  ", Note: "空IP丢"},        // 空 IP 整条丢
	})
	assert.Equal(t, "1.1.1.1,2.2.2.0/24", csv)
	assert.Equal(t, []datasourcestore.IPNote{
		{IP: "1.1.1.1", Note: "办公室"},
		{IP: "2.2.2.0/24", Note: ""},
	}, notes)
}

func TestEntriesToCSVAndNotes_Empty(t *testing.T) {
	csv, notes := entriesToCSVAndNotes(nil)
	assert.Equal(t, "", csv)
	assert.Empty(t, notes)
}
```

- [ ] **Step 5: 运行测试**

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site && go test ./internal/feature/datasource/ -run TestEntriesToCSVAndNotes -v`
Expected: 先 FAIL（未定义），实现后 PASS。

- [ ] **Step 6: 全包回归 + 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go build ./... && go test ./internal/feature/datasource/ ./internal/shell/datasourcestore/
git add internal/feature/datasource/operate_handler.go internal/feature/datasource/operate_handler_test.go
git commit -m "feat(ops-site): 白名单写路径拆分 IP推主站+备注本地全量替换"
```

---

### Task 4: 前端弹窗改表格 + 二级小弹窗（operate.html）

**Files:**
- Modify: `internal/feature/datasource/ui/operate.html`（白名单弹窗 DOM 约 47-66 行；JS 约 222-259 行；末尾事件绑定约 348-350 行）

**Interfaces:**
- Consumes: `GET/POST /api/operate/sql-exec` 的 `entries: [{ip, note}]`（Task 2/3）。
- 状态：模块级 `let wlEditingId = null; let wlEntries = [];`（当前编辑站点的条目工作副本）。

无自动化测试（原生 HTML/JS，无前端测试框架）；本任务用手工验证。

- [ ] **Step 1: 替换白名单主弹窗 DOM**

把 `#wlModal` 整块（当前 47-66 行，从 `<div class="ops-modal-overlay" id="wlModal">` 到其闭合 `</div>`）替换为：

```html
<div class="ops-modal-overlay" id="wlModal">
  <div class="ops-modal" style="max-width:620px">
    <div class="ops-modal-header" id="wl-title">配置 SQL 执行 IP 白名单</div>
    <div class="ops-modal-body">
      <div class="ops-page-sub" style="margin-bottom:12px">
        每行一个主站视角看到的 ops-site 出口 IP 或 CIDR，可为每行加备注。空白名单时即使总开关已打开也不可用。
      </div>
      <div id="wl-list"></div>
      <div style="display:flex;gap:8px;align-items:center;margin-top:10px">
        <button class="ops-btn ops-btn-sm ops-btn-primary" id="wl-add" type="button">＋ 添加 IP</button>
        <button class="ops-btn ops-btn-sm" id="wl-loopback" type="button">＋ 本机回环</button>
        <span class="ops-table-count">支持单个 IP 或 CIDR</span>
      </div>
    </div>
    <div class="ops-modal-footer">
      <button class="ops-btn" id="wl-cancel" type="button">取消</button>
      <button class="ops-btn ops-btn-primary" id="wl-save" type="button">保存白名单</button>
    </div>
  </div>
</div>

<div class="ops-modal-overlay" id="wlRowModal">
  <div class="ops-modal" style="max-width:420px">
    <div class="ops-modal-header" id="wlrow-title">添加 IP</div>
    <div class="ops-modal-body">
      <label class="ops-field-label">IP / CIDR</label>
      <input id="wlrow-ip" type="text" placeholder="例如 10.0.0.1 或 10.0.0.0/8"
        style="width:100%;padding:8px 10px;border:1px solid var(--border);border-radius:8px;font:13px ui-monospace,monospace;margin-bottom:10px">
      <label class="ops-field-label">备注（可空）</label>
      <input id="wlrow-note" type="text" placeholder="例如 办公室出口"
        style="width:100%;padding:8px 10px;border:1px solid var(--border);border-radius:8px">
      <div id="wlrow-err" style="color:#dc2626;font-size:12px;margin-top:8px;min-height:16px"></div>
    </div>
    <div class="ops-modal-footer">
      <button class="ops-btn" id="wlrow-cancel" type="button">取消</button>
      <button class="ops-btn ops-btn-primary" id="wlrow-ok" type="button">确定</button>
    </div>
  </div>
</div>
```

- [ ] **Step 2: 替换白名单 JS（openWhitelist → saveWhitelist 段）**

把当前 222-259 行（`let wlEditingId = null;` 到 `saveWhitelist` 函数结尾的 `finally{ $('#wl-save').disabled = false; } }`）整段替换为：

```javascript
let wlEditingId = null;
let wlEntries = [];       // [{ip, note}] 当前编辑站点的工作副本
let wlRowEditIdx = -1;    // 二级弹窗：>=0 表示编辑该下标，-1 表示新增

window.openWhitelist = function(id){
  const row = allRows.find(s=>s.id===id); if(!row) return;
  wlEditingId = id;
  const s = sqlExecResults[id] || {};
  // 优先用 entries；老响应只有 whitelist 串时降级切分（备注空）
  if(Array.isArray(s.entries)){
    wlEntries = s.entries.map(e=>({ ip:e.ip, note:e.note||'' }));
  }else{
    wlEntries = (s.whitelist||'').split(',').map(x=>x.trim()).filter(Boolean).map(ip=>({ ip, note:'' }));
  }
  $('#wl-title').textContent = `配置 SQL 执行 IP 白名单 · ${row.name}`;
  renderWlList();
  $('#wlModal').classList.add('show');
};
function closeWhitelist(){ $('#wlModal').classList.remove('show'); wlEditingId = null; wlEntries = []; }

function renderWlList(){
  if(!wlEntries.length){
    $('#wl-list').innerHTML = '<div class="ops-table-count" style="padding:8px 0">暂无 IP，点击下方「添加 IP」</div>';
    return;
  }
  const rows = wlEntries.map((e,i)=>
    `<tr>
      <td style="font:13px ui-monospace,monospace">${esc(e.ip)}</td>
      <td>${esc(e.note)||'<span class="ops-table-count">—</span>'}</td>
      <td style="white-space:nowrap;text-align:right">
        <button class="ops-btn ops-btn-sm" onclick="wlEditRow(${i})">编辑</button>
        <button class="ops-btn-danger ops-btn-sm" onclick="wlDelRow(${i})">删除</button>
      </td>
    </tr>`).join('');
  $('#wl-list').innerHTML =
    `<table class="ops-table" style="width:100%">
      <thead><tr><th>IP / CIDR</th><th>备注</th><th style="text-align:right">操作</th></tr></thead>
      <tbody>${rows}</tbody>
    </table>`;
}
window.wlDelRow = function(i){ wlEntries.splice(i,1); renderWlList(); };
window.wlEditRow = function(i){ openWlRow(i); };

// 二级小弹窗：新增/编辑单行
function openWlRow(idx){
  wlRowEditIdx = idx;
  const e = idx>=0 ? wlEntries[idx] : { ip:'', note:'' };
  $('#wlrow-title').textContent = idx>=0 ? '编辑 IP' : '添加 IP';
  $('#wlrow-ip').value = e.ip;
  $('#wlrow-note').value = e.note;
  $('#wlrow-err').textContent = '';
  $('#wlRowModal').classList.add('show');
  $('#wlrow-ip').focus();
}
function closeWlRow(){ $('#wlRowModal').classList.remove('show'); wlRowEditIdx = -1; }

// isValidIPOrCIDR 基础格式校验：IPv4/IPv6 单 IP 或带掩码 CIDR。
function isValidIPOrCIDR(s){
  s = s.trim();
  const m = s.match(/^([^/]+)(?:\/(\d{1,3}))?$/);
  if(!m) return false;
  const host = m[1], mask = m[2];
  const isV4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.test(host)
    && host.split('.').every(o=>Number(o)>=0 && Number(o)<=255);
  const isV6 = /^[0-9a-fA-F:]+$/.test(host) && host.includes(':');
  if(!isV4 && !isV6) return false;
  if(mask !== undefined){
    const mx = isV4 ? 32 : 128;
    if(Number(mask) < 0 || Number(mask) > mx) return false;
  }
  return true;
}

function saveWlRow(){
  const ip = $('#wlrow-ip').value.trim();
  const note = $('#wlrow-note').value.trim();
  if(!ip){ $('#wlrow-err').textContent = 'IP 不能为空'; return; }
  if(!isValidIPOrCIDR(ip)){ $('#wlrow-err').textContent = '不是合法的 IP 或 CIDR'; return; }
  const dupIdx = wlEntries.findIndex((e,i)=> e.ip===ip && i!==wlRowEditIdx);
  if(dupIdx>=0){ $('#wlrow-err').textContent = '该 IP 已存在'; return; }
  if(wlRowEditIdx>=0){ wlEntries[wlRowEditIdx] = { ip, note }; }
  else { wlEntries.push({ ip, note }); }
  closeWlRow(); renderWlList();
}

function appendLoopback(){
  for(const ip of ['127.0.0.1','::1']) if(!wlEntries.some(e=>e.ip===ip)) wlEntries.push({ ip, note:'本机回环' });
  renderWlList();
}

async function saveWhitelist(){
  if(!wlEditingId) return;
  const id = wlEditingId;
  const row = allRows.find(s=>s.id===id);
  $('#wl-save').disabled = true;
  try{
    const r = await fetch(API + '/sql-exec/whitelist', {
      method:'POST', headers:{'Content-Type':'application/json'},
      body: JSON.stringify({ id, entries: wlEntries.map(e=>({ ip:e.ip, note:e.note })) }),
    });
    if(!r.ok) throw new Error(await responseError(r, '保存失败'));
    const j = await r.json();
    if(j.ok === false) throw new Error(j.message || '保存失败');
    sqlExecResults[id] = { available:true, enabled:j.enabled, whitelist_empty:j.whitelist_empty, whitelist:j.whitelist||'', entries:j.entries||[] };
    renderTable(); closeWhitelist();
    let tip = `${row ? row.name : id}：白名单已保存`;
    if(j.whitelist_empty) tip += '（当前为空，SQL 执行仍不可用）';
    else if(j.enabled === false) tip += '（总开关未打开，仍不可用）';
    OpsUI.toast(tip, { type: (j.whitelist_empty || j.enabled===false) ? 'err' : 'ok' });
  }catch(e){
    OpsUI.toast('保存失败：' + (e.message || '未知错误'), { type:'err' });
  }finally{ $('#wl-save').disabled = false; }
}
```

- [ ] **Step 3: 更新事件绑定**

把当前末尾 `$('#wl-cancel').onclick = closeWhitelist;` / `$('#wl-save').onclick = saveWhitelist;` / `$('#wl-loopback').onclick = appendLoopback;` 三行替换为：

```javascript
$('#wl-cancel').onclick = closeWhitelist;
$('#wl-save').onclick = saveWhitelist;
$('#wl-loopback').onclick = appendLoopback;
$('#wl-add').onclick = ()=>openWlRow(-1);
$('#wlrow-cancel').onclick = closeWlRow;
$('#wlrow-ok').onclick = saveWlRow;
```

- [ ] **Step 4: 编译前端资源确认无破坏**

operate.html 是 `go:embed` 的静态文件，无独立前端构建。验证 ops-site 能编译（embed 完整性）：

Run: `cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site && go build ./...`
Expected: 无错误。

- [ ] **Step 5: 手工验证（浏览器）**

按 aib-guard-browser 用 `agent-browser` 打开数据源运营页，验证：
1. 某站点点「白名单」→ 弹窗以表格展示现有 IP + 备注（老数据备注列显示「—」）。
2. 「＋ 添加 IP」→ 二级弹窗填 IP+备注 → 确定 → 主表格新增一行。
3. 非法 IP（如 `999.1.1.1`、`abc`）→ 二级弹窗报「不是合法的 IP 或 CIDR」，不关闭。
4. 重复 IP → 报「该 IP 已存在」。
5. 编辑某行 → 改备注 → 确定 → 表格更新。删除某行 → 表格移除。
6. 「保存白名单」→ toast 成功 → 重新打开弹窗，IP 与备注均正确回读。
7. 全删后保存 → badge 显示「已开 · 白名单空」（若总开关开）。

- [ ] **Step 6: 提交**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
git add internal/feature/datasource/ui/operate.html
git commit -m "feat(ops-site): 白名单弹窗改表格+二级小弹窗支持每行备注"
```

---

## 收尾验证

- [ ] **全量测试 + 构建**

```bash
cd /Volumes/DevSpace/codespace/lingmiao-cc/extends/new-api/ops-site
go build ./... && go test ./internal/...
```
Expected: 构建通过，测试全绿。

- [ ] **调 superpowers-verification-before-completion 做完成前核验。**

## Self-Review 结论

- **Spec 覆盖**：本地表（Task 1）、读路径 join（Task 2）、写路径拆分（Task 3）、前端表格+小弹窗（Task 4）、测试功能已砍（无任务，符合 spec 非目标）、主站零改动（全程未触主站）。全覆盖。
- **占位符**：无 TBD/TODO；所有代码步给出完整代码。
- **类型一致**：`IPNote{IP,Note}`、`ListIPNotes`、`ReplaceIPNotes`、`splitWhitelistIPs`、`entriesToCSVAndNotes`、`wlEntry{IP,Note}` 在 Task 1-3 定义与引用一致；前端 `entries:[{ip,note}]` 与后端 JSON 字段一致。
- **锁行为不锁实现**：Go 代码块为测试契约与既定拆分逻辑（沿用 spec 明确算法）；前端 IP 校验为行为要求。一致性规则（主站 IP 为准、空 note 不落库、去重保留首次）均以断言锁定。

