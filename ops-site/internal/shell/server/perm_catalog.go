package server

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
)

// 细粒度权限 ID 常量（存入 ops_role_perm.feature_id，零 schema 变更）。
const (
	permAnalyticsOverview = "analytics-overview"
	permAnalyticsRank     = "analytics-rank"
	permAnalyticsBills    = "analytics-bills"
	permAnalyticsLogs     = "analytics-logs"
	// Reserved for the super-admin-only destructive governance entry; not a delegatable role permission.
	permAnalyticsErrorGovernance = "analytics-error-governance"

	permDatasourceMonitor      = "datasource-monitor"
	permDatasourceOperate      = "datasource-operate"
	permDatasourceUpstream     = "datasource-upstream"
	permDatasourceLinked       = "datasource-linked"
	permDatasourceOps          = "datasource-ops"
	permDatasourceMonitorSites = "datasource-monitor-sites"

	permProbeIntelligence = "probe-intelligence"
	permProbeAvailability = "probe-availability"

	permLinkedSitePrefix = "linked-site:"
	permOpsSitePrefix    = "ops-site:"
)

// linkedSiteSummary 是从 datasource 库只读查出的关联/运维站点摘要，用于权限目录和导航判定。
type linkedSiteSummary struct {
	ID       int64
	Name     string
	Category string
	Enabled  bool
}

// featureView 供前端权限矩阵和审计下拉使用的权限项描述。
type featureView struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Group       string            `json:"group,omitempty"`
	GroupOrder  int               `json:"group_order,omitempty"`
	Description string            `json:"description,omitempty"`
	Levels      []string          `json:"levels,omitempty"`
	LevelLabels map[string]string `json:"level_labels,omitempty"`
	Kind        string            `json:"kind,omitempty"`
	SiteID      int64             `json:"site_id,omitempty"`
	Enabled     *bool             `json:"enabled,omitempty"`
}

func linkedSitePermID(id int64) string { return fmt.Sprintf("%s%d", permLinkedSitePrefix, id) }
func opsSitePermID(id int64) string    { return fmt.Sprintf("%s%d", permOpsSitePrefix, id) }

func (s *Server) hasMountedFeature(id string) bool {
	for _, f := range s.opts.AllFeatures {
		if f.ID() == id {
			return true
		}
	}
	return false
}

// listLinkedSitesSummary 从 datasource 本地库只读查询关联/运维站点摘要。
// LocalDB 未配置或表不存在时安全降级返回 nil。
func (s *Server) listLinkedSitesSummary() []linkedSiteSummary {
	if s.opts.Deps.LocalDB == nil {
		return nil
	}
	db := s.opts.Deps.LocalDB("datasource")
	if db == nil {
		return nil
	}
	rows, err := db.Query(`SELECT id, name, category, enabled FROM ds_linked_sites ORDER BY category, sort, id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []linkedSiteSummary
	for rows.Next() {
		var item linkedSiteSummary
		var enabled int
		if err := rows.Scan(&item.ID, &item.Name, &item.Category, &enabled); err != nil {
			continue
		}
		item.Enabled = enabled != 0
		out = append(out, item)
	}
	return out
}

// buildPermissionCatalog 按现行菜单分布与动态关联/运维站点构建角色可授权权限目录。
func (s *Server) buildPermissionCatalog() []featureView {
	mounted := make(map[string]string, len(s.opts.AllFeatures))
	for _, f := range s.opts.AllFeatures {
		mounted[f.ID()] = f.Title()
	}

	readOnly := []string{authz.LevelRead}
	readWrite := []string{authz.LevelRead, authz.LevelWrite}
	accessWrite := []string{authz.LevelWrite}
	accessWriteLabels := map[string]string{authz.LevelWrite: "允许访问"}
	accessReadLabels := map[string]string{authz.LevelRead: "允许访问"}

	var out []featureView
	seen := make(map[string]bool)
	add := func(v featureView) {
		if seen[v.ID] {
			return
		}
		seen[v.ID] = true
		out = append(out, v)
	}

	// 1. 渠道与运营
	add(featureView{ID: permAnalyticsOverview, Title: "经营总览", Group: "渠道与运营", GroupOrder: 1, Description: "查看经营总览分析页", Levels: readOnly})
	add(featureView{ID: permAnalyticsRank, Title: "分类排行", Group: "渠道与运营", GroupOrder: 1, Description: "查看分类排行分析页", Levels: readOnly})
	if mounted["channel"] != "" {
		add(featureView{ID: "channel", Title: "渠道管理", Group: "渠道与运营", GroupOrder: 1, Description: "查看与管理渠道启停、编辑与测速", Levels: readWrite})
	}
	add(featureView{ID: permAnalyticsBills, Title: "账单中心", Group: "渠道与运营", GroupOrder: 1, Description: "查看与管理账单（确认生成、取消、作废、删除）", Levels: readWrite})

	// 2. 日志与监控
	add(featureView{ID: permAnalyticsLogs, Title: "日志查询", Group: "日志与监控", GroupOrder: 2, Description: "查看分析站日志查询", Levels: readOnly})
	if mounted["errmon"] != "" {
		add(featureView{ID: "errmon", Title: "错误监控 · 报错监控", Group: "日志与监控", GroupOrder: 2, Description: "查看报错事件、链路追踪与告警处置", Levels: readWrite})
	}
	if mounted["latmon"] != "" {
		add(featureView{ID: "latmon", Title: "错误监控 · 延迟预警", Group: "日志与监控", GroupOrder: 2, Description: "查看延迟预警事件、配置阈值与确认", Levels: readWrite})
	}
	if mounted["billingalert"] != "" {
		add(featureView{ID: "billingalert", Title: "错误监控 · 扣费异常", Group: "日志与监控", GroupOrder: 2, Description: "查看扣费异常记录与核对处置", Levels: readWrite})
	}
	if mounted["datasource"] != "" {
		add(featureView{ID: permDatasourceMonitor, Title: "余额监控 · 渠道余额", Group: "日志与监控", GroupOrder: 2, Description: "查看上游渠道余额、手动刷新与告警配置", Levels: readWrite})
	}
	if mounted["userbalance"] != "" {
		add(featureView{ID: "userbalance", Title: "余额监控 · 用户余额", Group: "日志与监控", GroupOrder: 2, Description: "查看用户与令牌余额、配置告警与额度调整", Levels: readWrite})
	}

	// 3. 测试与监测
	if mounted["datasource"] != "" {
		add(featureView{ID: permProbeIntelligence, Title: "智力监测", Group: "测试与监测", GroupOrder: 3, Description: "访问智力监测外站", Levels: readOnly})
		add(featureView{ID: permProbeAvailability, Title: "可用性监测", Group: "测试与监测", GroupOrder: 3, Description: "访问可用性监测外站", Levels: readOnly})
	}
	if mounted["modeltest"] != "" {
		add(featureView{ID: "modeltest", Title: "模型测试", Group: "测试与监测", GroupOrder: 3, Description: "单次模型调试与测试模板维护", Levels: readWrite})
	}
	if mounted["benchmark"] != "" {
		add(featureView{ID: "benchmark", Title: "性能压测", Group: "测试与监测", GroupOrder: 3, Description: "查看压测报告与发起压测任务", Levels: readWrite})
	}

	// 4. 系统与运维
	if mounted["logsync"] != "" {
		add(featureView{ID: "logsync", Title: "日志同步", Group: "系统与运维", GroupOrder: 4, Description: "查看日志同步任务与手动触发同步", Levels: readWrite})
	}
	if mounted["sqltpl"] != "" {
		add(featureView{ID: "sqltpl", Title: "SQL 模板", Group: "系统与运维", GroupOrder: 4, Description: "查看与执行 SQL 模板", Levels: readWrite})
	}
	if mounted["datasource"] != "" {
		add(featureView{ID: permDatasourceOperate, Title: "数据源 · 运营站点", Group: "系统与运维", GroupOrder: 4, Description: "管理运营站点、分析站嵌入密钥与 SQL 执行开关", Levels: readWrite})
		add(featureView{ID: permDatasourceUpstream, Title: "数据源 · 上游站点", Group: "系统与运维", GroupOrder: 4, Description: "管理上游渠道余额数据源、导入导出与 RPA", Levels: readWrite})
		add(featureView{ID: permDatasourceLinked, Title: "数据源 · 关联系统配置", Group: "系统与运维", GroupOrder: 4, Description: "增删改顶栏关联系统站点清单", Levels: readWrite})
		add(featureView{ID: permDatasourceOps, Title: "数据源 · 运维系统配置", Group: "系统与运维", GroupOrder: 4, Description: "增删改运维中心站点清单", Levels: readWrite})
		add(featureView{ID: permDatasourceMonitorSites, Title: "数据源 · 监控站点配置", Group: "系统与运维", GroupOrder: 4, Description: "增删改智力/可用性监测站清单", Levels: readWrite})
	}
	if mounted["alert"] != "" {
		add(featureView{ID: "alert", Title: "通知中心", Group: "系统与运维", GroupOrder: 4, Description: "查看钉钉通知通道与发送测试消息", Levels: readWrite})
	}

	// 兜底保留未在菜单目录显式登记、但已挂载且未隐藏的扩展 feature（如单测 fakeFeature）。
	for _, f := range s.opts.AllFeatures {
		id := f.ID()
		if authzExempt(id) || shellHiddenIDs[id] || id == "datasource" || seen[id] {
			continue
		}
		g := groupOf(id)
		add(featureView{
			ID:         id,
			Title:      f.Title(),
			Group:      groupTitle(g),
			GroupOrder: groupOrder(g),
			Levels:     readWrite,
		})
	}

	// 5. 关联系统（按已登记站点精细下放）与 6. 运维系统
	if mounted["datasource"] != "" {
		for _, site := range s.listLinkedSitesSummary() {
			enabled := site.Enabled
			if site.Category == "ops" {
				add(featureView{
					ID:          opsSitePermID(site.ID),
					Title:       site.Name,
					Group:       "运维系统",
					GroupOrder:  6,
					Description: "允许在运维中心查看并打开该运维站点",
					Levels:      readOnly,
					LevelLabels: accessReadLabels,
					Kind:        "ops-site",
					SiteID:      site.ID,
					Enabled:     &enabled,
				})
				continue
			}
			add(featureView{
				ID:          linkedSitePermID(site.ID),
				Title:       site.Name,
				Group:       "关联系统",
				GroupOrder:  5,
				Description: "允许从顶栏访问并登录操作该关联系统",
				Levels:      accessWrite,
				LevelLabels: accessWriteLabels,
				Kind:        "linked-site",
				SiteID:      site.ID,
				Enabled:     &enabled,
			})
		}
	}

	return out
}

// resolvePermLevel 在用户权限表中解析细粒度权限级别，并兼容旧 "datasource" 父权限回退。
func resolvePermLevel(perms map[string]string, permID string) string {
	if lvl := perms[permID]; lvl != "" {
		return lvl
	}
	legacyDS := perms["datasource"]
	if legacyDS == "" {
		return ""
	}
	switch permID {
	case permDatasourceMonitor,
		permDatasourceOperate,
		permDatasourceUpstream,
		permDatasourceLinked,
		permDatasourceOps,
		permDatasourceMonitorSites:
		return legacyDS
	case permProbeIntelligence, permProbeAvailability:
		return authz.LevelRead
	}
	if strings.HasPrefix(permID, permLinkedSitePrefix) {
		return legacyDS
	}
	if strings.HasPrefix(permID, permOpsSitePrefix) {
		return authz.LevelRead
	}
	return ""
}

func levelSatisfies(actual, required string) bool {
	if required == "" || required == authz.LevelRead {
		return actual == authz.LevelRead || actual == authz.LevelWrite
	}
	return actual == authz.LevelWrite
}

func maxLevel(levels ...string) string {
	best := ""
	for _, l := range levels {
		if l == authz.LevelWrite {
			return authz.LevelWrite
		}
		if l == authz.LevelRead {
			best = authz.LevelRead
		}
	}
	return best
}

func hasAnyPrefixPerm(perms map[string]string, prefix string) bool {
	for k, v := range perms {
		if strings.HasPrefix(k, prefix) && v != "" {
			return true
		}
	}
	return false
}

func (s *Server) userPermMap(user string) (perms map[string]string, isFullAccess bool, userOK bool) {
	if s.opts.Authz == nil || s.isSuperAdmin(user) {
		return nil, true, true
	}
	perms, ok := s.opts.Authz.UserPerms(user)
	if !ok {
		return nil, false, false
	}
	return perms, false, true
}

// requestHasPerm 注入到 shell.Deps.HasPerm，供 feature handler 做细粒度数据过滤与写越权校验。
func (s *Server) requestHasPerm(r *http.Request, permID, requiredLevel string) bool {
	user := s.currentUser(r)
	perms, full, ok := s.userPermMap(user)
	if !ok {
		return false
	}
	if full {
		return true
	}
	return levelSatisfies(resolvePermLevel(perms, permID), requiredLevel)
}

func (s *Server) userHasLinkedSiteAccess(perms map[string]string, full bool) bool {
	if full {
		return true
	}
	if perms["datasource"] != "" {
		return true
	}
	return hasAnyPrefixPerm(perms, permLinkedSitePrefix)
}

func (s *Server) userHasOpsSiteAccess(perms map[string]string, full bool) bool {
	if full {
		return true
	}
	if perms["datasource"] != "" {
		return true
	}
	return hasAnyPrefixPerm(perms, permOpsSitePrefix)
}

func (s *Server) hasVisibleOpsSites(perms map[string]string, full bool) bool {
	if !s.hasMountedFeature("datasource") {
		return false
	}
	sites := s.listLinkedSitesSummary()
	for _, st := range sites {
		if st.Category != "ops" || !st.Enabled {
			continue
		}
		if full || resolvePermLevel(perms, opsSitePermID(st.ID)) != "" {
			return true
		}
	}
	return false
}

// datasourcePermLevelForRequest 对 /f/datasource/* 路由执行精细化权限解析，返回 (有效权限级别, 审计 featureID)。
// 任何未显式匹配的子路径默认要求 datasource 任一管理写权或拒绝，坚持 fail-closed。
func (s *Server) datasourcePermLevelForRequest(r *http.Request, perms map[string]string) (level string, auditID string) {
	sub := strings.TrimPrefix(r.URL.Path, "/f/datasource")
	isWrite := authz.IsWriteMethod(r.Method)
	resolve := func(id string) string { return resolvePermLevel(perms, id) }

	switch {
	case sub == "" || sub == "/":
		return maxLevel(
			resolve(permDatasourceOperate),
			resolve(permDatasourceUpstream),
			resolve(permDatasourceLinked),
			resolve(permDatasourceOps),
			resolve(permDatasourceMonitorSites),
		), "datasource"

	case sub == "/operate" || strings.HasPrefix(sub, "/api/operate"):
		return resolve(permDatasourceOperate), permDatasourceOperate

	case sub == "/upstream":
		return resolve(permDatasourceUpstream), permDatasourceUpstream

	case sub == "/monitor" || strings.HasPrefix(sub, "/api/monitor/"):
		return resolve(permDatasourceMonitor), permDatasourceMonitor

	case sub == "/api/upstream/targets":
		if !isWrite {
			// 渠道余额监控只读列表走 view=monitor；上游站点管理走全量视图（handler 内也会二次强制脱敏）。
			if r.URL.Query().Get("view") == "monitor" {
				return maxLevel(resolve(permDatasourceUpstream), resolve(permDatasourceMonitor)), permDatasourceMonitor
			}
			return resolve(permDatasourceUpstream), permDatasourceUpstream
		}
		return resolve(permDatasourceUpstream), permDatasourceUpstream

	case strings.HasPrefix(sub, "/api/upstream/targets/") && strings.HasSuffix(sub, "/trend"):
		return maxLevel(resolve(permDatasourceUpstream), resolve(permDatasourceMonitor)), permDatasourceMonitor

	case sub == "/api/upstream/test-connection":
		// 渠道余额页允许有 datasource-monitor 写权限者对已登记站点刷新余额（handler 内校验不得覆盖自定义 url/sk）。
		return maxLevel(resolve(permDatasourceUpstream), resolve(permDatasourceMonitor)), permDatasourceUpstream

	case strings.HasPrefix(sub, "/api/upstream"):
		return resolve(permDatasourceUpstream), permDatasourceUpstream

	case sub == "/linked":
		return resolve(permDatasourceLinked), permDatasourceLinked

	case sub == "/ops-linked":
		return resolve(permDatasourceOps), permDatasourceOps

	case sub == "/api/linked/sites":
		cat := strings.TrimSpace(r.URL.Query().Get("category"))
		scope := strings.TrimSpace(r.URL.Query().Get("scope"))
		if !isWrite {
			if cat == "ops" {
				if scope == "manage" {
					return resolve(permDatasourceOps), permDatasourceOps
				}
				if lvl := resolve(permDatasourceOps); lvl != "" {
					return lvl, permDatasourceOps
				}
				if s.userHasOpsSiteAccess(perms, false) {
					return authz.LevelRead, "ops-sites"
				}
				return "", "ops-sites"
			}
			// 默认 linked 分类
			if scope == "manage" {
				return resolve(permDatasourceLinked), permDatasourceLinked
			}
			if lvl := resolve(permDatasourceLinked); lvl != "" {
				return lvl, permDatasourceLinked
			}
			if s.userHasLinkedSiteAccess(perms, false) {
				return authz.LevelRead, "linked-sites"
			}
			return "", "linked-sites"
		}
		// 写操作（POST/PUT/DELETE）：只要拥有任一分类的配置写权限就放行到 handler，
		// handler 会按真实 category 做严格二次校验，避免越权改删另一分类。
		return maxLevel(resolve(permDatasourceLinked), resolve(permDatasourceOps)), permDatasourceLinked

	case sub == "/view" || sub == "/login":
		rawID := strings.TrimSpace(r.URL.Query().Get("id"))
		if rawID != "" {
			if sid, err := strconv.ParseInt(rawID, 10, 64); err == nil && sid > 0 {
				pid := linkedSitePermID(sid)
				lvl := resolve(pid)
				if sub == "/login" && lvl != authz.LevelWrite {
					return "", pid
				}
				return lvl, pid
			}
			return "", "linked-sites"
		}
		if s.userHasLinkedSiteAccess(perms, false) {
			return authz.LevelRead, "linked-sites"
		}
		return "", "linked-sites"

	case sub == "/ops-view":
		if s.userHasOpsSiteAccess(perms, false) {
			return authz.LevelRead, "ops-sites"
		}
		return "", "ops-sites"

	case strings.HasPrefix(sub, "/proxy/"):
		rest := strings.TrimPrefix(sub, "/proxy/")
		idPart := rest
		tail := ""
		if idx := strings.IndexByte(rest, '/'); idx >= 0 {
			idPart = rest[:idx]
			tail = rest[idx:]
		}
		sid, err := strconv.ParseInt(idPart, 10, 64)
		if err != nil || sid <= 0 {
			return "", "linked-sites"
		}
		pid := linkedSitePermID(sid)
		lvl := resolve(pid)
		// 代登录状态查询与清除会话允许由「数据源 · 关联系统」管理员在配置页操作，
		// 但目标站点业务反代路径严格只认具体站点权限 linked-site:<id>。
		if tail == "/__ops/auth-status" || tail == "/__ops/auth-clear" {
			return maxLevel(lvl, resolve(permDatasourceLinked)), pid
		}
		return lvl, pid

	case sub == "/monitor-sites":
		return resolve(permDatasourceMonitorSites), permDatasourceMonitorSites

	case sub == "/api/monitor-sites":
		if !isWrite {
			return maxLevel(
				resolve(permDatasourceMonitorSites),
				resolve(permProbeIntelligence),
				resolve(permProbeAvailability),
			), permDatasourceMonitorSites
		}
		return resolve(permDatasourceMonitorSites), permDatasourceMonitorSites

	case strings.HasPrefix(sub, "/monitor-proxy/"):
		return maxLevel(
			resolve(permProbeIntelligence),
			resolve(permProbeAvailability),
			resolve(permDatasourceMonitorSites),
		), "probe-monitor"
	}

	// 未知路径：仅兼容旧 datasource 全权或拒访。
	return perms["datasource"], "datasource"
}

var (
	refererProxyIDRe = regexp.MustCompile(`/f/datasource/(proxy|monitor-proxy)/(\d+)(?:/|$)`)
	refererViewIDRe  = regexp.MustCompile(`/f/datasource/(?:view|login)\b`)
)

// allowRootNextRequest 校验非超管访问 /_next/* 根静态资源反代时的站点归属权限，防止跨站旁路。
func (s *Server) allowRootNextRequest(r *http.Request, perms map[string]string) bool {
	// 1. 优先从 Referer 识别来源站点。
	if ref := r.Referer(); ref != "" {
		if m := refererProxyIDRe.FindStringSubmatch(ref); len(m) == 3 {
			sid, err := strconv.ParseInt(m[2], 10, 64)
			if err != nil || sid <= 0 {
				return false
			}
			if m[1] == "monitor-proxy" {
				return maxLevel(
					resolvePermLevel(perms, permProbeIntelligence),
					resolvePermLevel(perms, permProbeAvailability),
					resolvePermLevel(perms, permDatasourceMonitorSites),
				) != ""
			}
			return resolvePermLevel(perms, linkedSitePermID(sid)) != ""
		}
		if refererViewIDRe.MatchString(ref) {
			if u, err := url.Parse(ref); err == nil {
				if sid, err := strconv.ParseInt(u.Query().Get("id"), 10, 64); err == nil && sid > 0 {
					return resolvePermLevel(perms, linkedSitePermID(sid)) != ""
				}
			}
		}
	}
	// 2. 回退校验最近代理站点 cookie（ops_linked_site）。
	if ck, err := r.Cookie("ops_linked_site"); err == nil && ck.Value != "" {
		val := ck.Value
		if strings.HasPrefix(val, "m:") {
			return maxLevel(
				resolvePermLevel(perms, permProbeIntelligence),
				resolvePermLevel(perms, permProbeAvailability),
				resolvePermLevel(perms, permDatasourceMonitorSites),
			) != ""
		}
		if sid, err := strconv.ParseInt(val, 10, 64); err == nil && sid > 0 {
			return resolvePermLevel(perms, linkedSitePermID(sid)) != ""
		}
	}
	// 无站点上下文：需至少具备任一反代访问权限（避免完全无权用户探测）。
	return s.userHasLinkedSiteAccess(perms, false) ||
		maxLevel(
			resolvePermLevel(perms, permProbeIntelligence),
			resolvePermLevel(perms, permProbeAvailability),
			resolvePermLevel(perms, permDatasourceMonitorSites),
		) != ""
}

// buildEffectivePermsForMe 构建 /api/me 返回的完整有效权限映射，供前端精确渲染各菜单、子 Tab 与快捷入口。
func (s *Server) buildEffectivePermsForMe(perms map[string]string, full bool) map[string]string {
	out := make(map[string]string)
	catalog := s.buildPermissionCatalog()
	if full {
		for _, item := range catalog {
			lvl := authz.LevelWrite
			if len(item.Levels) == 1 && item.Levels[0] == authz.LevelRead {
				lvl = authz.LevelRead
			}
			out[item.ID] = lvl
		}
		// 聚合入口别名
		out["datasource"] = authz.LevelWrite
		out["error-monitor"] = authz.LevelWrite
		out["balance-monitor"] = authz.LevelWrite
		out["linked-sites"] = authz.LevelWrite
		out["ops-sites"] = authz.LevelRead
		out["admin"] = authz.LevelWrite
		out[permAnalyticsErrorGovernance] = authz.LevelWrite
		if s.opts.DingTalk.IsManaged() { out["dingtalk-admin"] = authz.LevelWrite }
		return out
	}

	for _, item := range catalog {
		if lvl := resolvePermLevel(perms, item.ID); lvl != "" {
			out[item.ID] = lvl
		}
	}
	// 透传任何额外存储的非目录权限（兼容旧键或扩展测试键）。
	for k, v := range perms {
		if k != permAnalyticsErrorGovernance && v != "" && out[k] == "" {
			out[k] = v
		}
	}
	// 聚合入口级别
	if lvl := maxLevel(
		out[permDatasourceOperate],
		out[permDatasourceUpstream],
		out[permDatasourceLinked],
		out[permDatasourceOps],
		out[permDatasourceMonitorSites],
	); lvl != "" {
		out["datasource"] = lvl
	}
	if lvl := maxLevel(out["errmon"], out["latmon"], out["billingalert"]); lvl != "" {
		out["error-monitor"] = lvl
	}
	if lvl := maxLevel(out[permDatasourceMonitor], out["userbalance"]); lvl != "" {
		out["balance-monitor"] = lvl
	}
	// linked-sites：取所有已授权 linked-site:* 中的最高级别
	linkedBest := ""
	for k, v := range out {
		if strings.HasPrefix(k, permLinkedSitePrefix) {
			linkedBest = maxLevel(linkedBest, v)
		}
	}
	if linkedBest == "" && perms["datasource"] != "" {
		linkedBest = perms["datasource"]
	}
	if linkedBest != "" {
		out["linked-sites"] = linkedBest
	}
	if s.userHasOpsSiteAccess(perms, false) {
		out["ops-sites"] = authz.LevelRead
	}
	return out
}
