package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/authz"
	"github.com/QuantumNous/new-api/ops-site/internal/shell/dingtalk"
)

func (s *Server) handleDingTalkSettings(w http.ResponseWriter,r *http.Request) {
	if !s.guardAdmin(w,r) { return }
	w.Header().Set("Cache-Control","no-store")
	view,err:=s.opts.DingTalk.Settings()
	if err!=nil {
		miniappError(w,http.StatusServiceUnavailable,"unavailable","钉钉管理存储不可用")
		return
	}
	s.dingTalkDiagMu.Lock()
	last := s.dingTalkLastLogin
	s.dingTalkDiagMu.Unlock()
	writeJSON(w,struct{
		dingtalk.SettingsView
		LastLogin *dingTalkLoginObservation `json:"last_login,omitempty"`
	}{view,last})
}

func (s *Server) handleDingTalkCheckConnection(w http.ResponseWriter,r *http.Request) {
	if !s.dingTalkAdminWrite(w,r) { return }
	writeJSON(w,s.opts.DingTalk.CheckConnection(r.Context()))
}

// dingTalkAdminWrite additionally restricts management to ordinary browser superadmin sessions.
func (s *Server) dingTalkAdminWrite(w http.ResponseWriter,r *http.Request) bool {
	if !s.guardAdmin(w,r) { return false }
	if VerifiedDingTalkUser(r)!="" || s.dingTalkUser(r)!="" || !strings.HasPrefix(r.Header.Get("Content-Type"),"application/json") {
		miniappError(w,http.StatusForbidden,"forbidden","请使用网页版超级管理员登录操作")
		return false
	}
	if site:=r.Header.Get("Sec-Fetch-Site"); site=="cross-site" {
		miniappError(w,http.StatusForbidden,"forbidden","跨站管理请求已拒绝")
		return false
	}
	w.Header().Set("Cache-Control","no-store")
	r.Body=http.MaxBytesReader(w,r.Body,8192)
	return true
}

func (s *Server) dingTalkAdminResult(w http.ResponseWriter,r *http.Request,action string,err error) {
	switch {
	case errors.Is(err,dingtalk.ErrInvalidChange):
		miniappError(w,http.StatusBadRequest,"invalid","参数无效或目标账号不可绑定")
	case errors.Is(err,dingtalk.ErrConflict):
		miniappError(w,http.StatusConflict,"conflict","状态已变化、账号已绑定或仍处于密钥过渡期，请刷新")
	case err!=nil:
		miniappError(w,http.StatusInternalServerError,"unavailable","操作未完成，请检查服务日志")
	default:
		// Managed store's own audit is transactional; mirror the non-secret action in the existing console.
		if err:=s.opts.Authz.WriteAudit(authz.AuditEntry{
			TS:time.Now().Unix(),Username:s.currentUser(r),FeatureID:"dingtalk",Method:r.Method,
			Path:r.URL.Path,StatusCode:http.StatusOK,Detail:action,
		});err!=nil {
			s.opts.Logger.Error("mirror dingtalk admin audit", "action",action,"err",err)
		}
		writeJSON(w,map[string]bool{"ok":true})
	}
}

func (s *Server) handleDingTalkConfig(w http.ResponseWriter,r *http.Request) {
	if !s.dingTalkAdminWrite(w,r) { return }
	var input dingtalk.SettingsUpdate
	if !decodeAdminJSON(w,r,&input) { return }
	s.dingTalkAdminResult(w,r,"config",s.opts.DingTalk.UpdateSettings(s.currentUser(r),input))
}

func (s *Server) handleDingTalkBinding(w http.ResponseWriter,r *http.Request) {
	if !s.dingTalkAdminWrite(w,r) { return }
	var input dingtalk.BindingChange
	if !decodeAdminJSON(w,r,&input) { return }
	s.dingTalkAdminMu.Lock()
	defer s.dingTalkAdminMu.Unlock()
	s.dingTalkAdminResult(w,r,"binding:"+input.Action,s.opts.DingTalk.ChangeBinding(s.currentUser(r),input))
}

func (s *Server) handleDingTalkRotate(w http.ResponseWriter,r *http.Request) {
	if !s.dingTalkAdminWrite(w,r) { return }
	var input struct { GraceMinutes *int `json:"grace_minutes"` }
	if !decodeAdminJSON(w,r,&input) { return }
	if input.GraceMinutes==nil {
		miniappError(w,http.StatusBadRequest,"invalid","必须明确选择轮换方式")
		return
	}
	s.dingTalkAdminResult(w,r,"rotate",s.opts.DingTalk.RotateKey(s.currentUser(r),*input.GraceMinutes))
}
