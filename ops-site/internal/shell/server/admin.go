package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
)

// isSuperAdmin 判断是否为环境变量超管（与 authz gate 逻辑保持一致）。
func (s *Server) isSuperAdmin(user string) bool {
	return user != "" && user == s.opts.AdminUser
}

// mountAdmin 注册所有 /admin/* 路由。仅当 opts.Authz != nil 时调用。
func (s *Server) mountAdmin() {
	s.mux.HandleFunc("GET /admin/", s.handleAdminPage)

	// 用户 API
	s.mux.HandleFunc("GET /admin/api/users", s.handleAdminListUsers)
	s.mux.HandleFunc("POST /admin/api/users", s.handleAdminCreateUser)
	s.mux.HandleFunc("POST /admin/api/users/real-name", s.handleAdminUpdateUserRealName)
	s.mux.HandleFunc("POST /admin/api/users/role", s.handleAdminSetUserRole)
	s.mux.HandleFunc("POST /admin/api/users/status", s.handleAdminSetUserStatus)
	s.mux.HandleFunc("POST /admin/api/users/password", s.handleAdminResetPassword)
	s.mux.HandleFunc("POST /admin/api/users/delete", s.handleAdminDeleteUser)

	// 角色 API
	s.mux.HandleFunc("GET /admin/api/roles", s.handleAdminListRoles)
	s.mux.HandleFunc("GET /admin/api/features", s.handleAdminListFeatures)
	s.mux.HandleFunc("POST /admin/api/roles", s.handleAdminCreateRole)
	s.mux.HandleFunc("POST /admin/api/roles/update", s.handleAdminUpdateRole)
	s.mux.HandleFunc("POST /admin/api/roles/delete", s.handleAdminDeleteRole)

	// 审计 API
	s.mux.HandleFunc("GET /admin/api/audit", s.handleAdminListAudit)
	s.mux.HandleFunc("GET /admin/dingtalk", s.handleAdminPage)
	s.mux.HandleFunc("GET /admin/api/dingtalk", s.handleDingTalkSettings)
	s.mux.HandleFunc("POST /admin/api/dingtalk/config", s.handleDingTalkConfig)
	s.mux.HandleFunc("POST /admin/api/dingtalk/check-connection", s.handleDingTalkCheckConnection)
	s.mux.HandleFunc("POST /admin/api/dingtalk/binding", s.handleDingTalkBinding)
	s.mux.HandleFunc("POST /admin/api/dingtalk/rotate", s.handleDingTalkRotate)
}

// guardAdmin 校验超管身份；非超管返回 403 并返回 false。
func (s *Server) guardAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !s.isSuperAdmin(s.currentUser(r)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

// decodeJSON 解析请求 body 到 v；失败自动写 400 并返回 false。
func decodeAdminJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

// ── 页面入口 ──────────────────────────────────────────────────────────────────

func (s *Server) handleAdminPage(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	shell.RedirectToApp(w, r)
}

// ── 用户 API ───────────────────────────────────────────────────────────────────

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	users, err := s.opts.Authz.ListUsers()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"users": users})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	var body struct {
		Username string `json:"username"`
		RealName string `json:"real_name"`
		Password string `json:"password"`
		RoleID   int64  `json:"role_id"`
	}
	if !decodeAdminJSON(w, r, &body) {
		return
	}
	// 不允许与 env 超管同名（精确匹配，与 isSuperAdmin 一致）
	if body.Username == s.opts.AdminUser {
		http.Error(w, "username conflicts with super admin", http.StatusBadRequest)
		return
	}
	if len(body.Password) < 6 {
		http.Error(w, "password must be at least 6 characters", http.StatusBadRequest)
		return
	}
	if err := s.opts.Authz.CreateUserWithRealName(body.Username, body.RealName, body.Password, body.RoleID); err != nil {
		if errors.Is(err, authz.ErrDuplicate) {
			http.Error(w, "username already exists", http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminUpdateUserRealName(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	var body struct {
		ID       int64  `json:"id"`
		RealName string `json:"real_name"`
	}
	if !decodeAdminJSON(w, r, &body) {
		return
	}
	if body.ID <= 0 {
		http.Error(w, "invalid user id", http.StatusBadRequest)
		return
	}
	if err := s.opts.Authz.UpdateUserRealName(body.ID, body.RealName); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminSetUserRole(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	var body struct {
		ID     int64 `json:"id"`
		RoleID int64 `json:"role_id"`
	}
	if !decodeAdminJSON(w, r, &body) {
		return
	}
	if err := s.opts.Authz.SetUserRole(body.ID, body.RoleID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminSetUserStatus(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	var body struct {
		ID     int64 `json:"id"`
		Status int   `json:"status"`
	}
	if !decodeAdminJSON(w, r, &body) {
		return
	}
	if body.Status != 0 && body.Status != 1 {
		http.Error(w, "invalid user status", http.StatusBadRequest)
		return
	}
	s.dingTalkAdminMu.Lock()
	defer s.dingTalkAdminMu.Unlock()
	if body.Status == 0 {
		if err := s.opts.DingTalk.RevokeAccount(s.currentUser(r), body.ID); err != nil {
			http.Error(w, "撤销钉钉绑定失败，未停用账号", http.StatusInternalServerError)
			return
		}
	}
	if err := s.opts.Authz.SetUserStatus(body.ID, body.Status); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminResetPassword(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	var body struct {
		ID       int64  `json:"id"`
		Password string `json:"password"`
	}
	if !decodeAdminJSON(w, r, &body) {
		return
	}
	if len(body.Password) < 6 {
		http.Error(w, "password must be at least 6 characters", http.StatusBadRequest)
		return
	}
	if err := s.opts.Authz.ResetPassword(body.ID, body.Password); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	var body struct {
		ID int64 `json:"id"`
	}
	if !decodeAdminJSON(w, r, &body) {
		return
	}
	s.dingTalkAdminMu.Lock()
	defer s.dingTalkAdminMu.Unlock()
	if err := s.opts.DingTalk.RevokeAccount(s.currentUser(r), body.ID); err != nil {
		http.Error(w, "撤销钉钉绑定失败，未删除账号", http.StatusInternalServerError)
		return
	}
	if err := s.opts.Authz.DeleteUser(body.ID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ── 角色 API ───────────────────────────────────────────────────────────────────

// roleView 角色列表视图，含 perms 和关联用户数。
type roleView struct {
	ID        int64         `json:"id"`
	Name      string        `json:"name"`
	CreatedAt int64         `json:"created_at"`
	UpdatedAt int64         `json:"updated_at"`
	Perms     []authz.Perm  `json:"perms"`
	UserCount int           `json:"user_count"`
}

func (s *Server) handleAdminListRoles(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	roles, err := s.opts.Authz.ListRoles()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	users, err := s.opts.Authz.ListUsers()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// 统计每个角色的关联用户数
	countByRole := map[int64]int{}
	for _, u := range users {
		countByRole[u.RoleID]++
	}

	views := make([]roleView, 0, len(roles))
	for _, role := range roles {
		perms, err := s.opts.Authz.RolePerms(role.ID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		views = append(views, roleView{
			ID:        role.ID,
			Name:      role.Name,
			CreatedAt: role.CreatedAt,
			UpdatedAt: role.UpdatedAt,
			Perms:     perms,
			UserCount: countByRole[role.ID],
		})
	}
	writeJSON(w, map[string]any{"roles": views})
}

func (s *Server) handleAdminListFeatures(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	writeJSON(w, map[string]any{"features": s.buildPermissionCatalog()})
}

func (s *Server) handleAdminCreateRole(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	var body struct {
		Name  string       `json:"name"`
		Perms []authz.Perm `json:"perms"`
	}
	if !decodeAdminJSON(w, r, &body) {
		return
	}
	id, err := s.opts.Authz.CreateRole(body.Name, body.Perms)
	if err != nil {
		if errors.Is(err, authz.ErrDuplicate) {
			http.Error(w, "role name already exists", http.StatusConflict)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "id": id})
}

func (s *Server) handleAdminUpdateRole(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	var body struct {
		ID    int64        `json:"id"`
		Name  string       `json:"name"`
		Perms []authz.Perm `json:"perms"`
	}
	if !decodeAdminJSON(w, r, &body) {
		return
	}
	if err := s.opts.Authz.UpdateRole(body.ID, body.Name, body.Perms); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleAdminDeleteRole(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	var body struct {
		ID int64 `json:"id"`
	}
	if !decodeAdminJSON(w, r, &body) {
		return
	}
	if err := s.opts.Authz.DeleteRole(body.ID); err != nil {
		if errors.Is(err, authz.ErrRoleInUse) {
			// 查关联用户数后返回
			users, listErr := s.opts.Authz.ListUsers()
			if listErr != nil {
				http.Error(w, listErr.Error(), http.StatusInternalServerError)
				return
			}
			n := 0
			for _, u := range users {
				if u.RoleID == body.ID {
					n++
				}
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusConflict)
			_, _ = fmt.Fprintf(w, `{"in_use":%d}`, n)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// ── 审计 API ──────────────────────────────────────────────────────────────────

func (s *Server) handleAdminListAudit(w http.ResponseWriter, r *http.Request) {
	if !s.guardAdmin(w, r) {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	sinceTS, _ := strconv.ParseInt(q.Get("since"), 10, 64)

	entries, err := s.opts.Authz.ListAudit(authz.AuditFilter{
		Username:  q.Get("username"),
		FeatureID: q.Get("feature"),
		SinceTS:   sinceTS,
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"entries": entries})
}

