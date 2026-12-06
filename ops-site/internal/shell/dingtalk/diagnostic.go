package dingtalk

import (
	"context"
	"errors"
	"fmt"
	"net"
)

// LoginFailure contains only fixed stage/code identifiers and numeric upstream status.
// It never retains the authorization code, credentials, response body or upstream URL.
type LoginFailure struct {
	Stage string `json:"stage"`
	Code string `json:"code"`
	PlatformCode int `json:"platform_code,omitempty"`
	HTTPStatus int `json:"upstream_http_status,omitempty"`
}

func (e *LoginFailure) Error() string {
	return fmt.Sprintf("dingtalk %s: %s",e.Stage,e.Code)
}

type upstreamStatusError struct { Status int }
func (e *upstreamStatusError) Error() string { return fmt.Sprintf("dingtalk upstream HTTP %d",e.Status) }

func newLoginFailure(stage,code string,err error) *LoginFailure {
	f := &LoginFailure{Stage:stage,Code:code}
	var status *upstreamStatusError
	var netErr net.Error
	switch {
	case errors.As(err,&status):
		f.HTTPStatus=status.Status
	case errors.Is(err,context.DeadlineExceeded) || (errors.As(err,&netErr) && netErr.Timeout()):
		f.Code="upstream_timeout"
	default:
		// Do not wrap an arbitrary error: net/http may include the secret-bearing request URL.
	}
	return f
}

type LoginDiagnostic struct {
	State string `json:"state"`
	Stage string `json:"stage"`
	Code string `json:"code"`
	Message string `json:"message"`
	PlatformCode int `json:"platform_code,omitempty"`
	HTTPStatus int `json:"upstream_http_status,omitempty"`
}

func DescribeLoginFailure(err error) LoginDiagnostic {
	d := LoginDiagnostic{State:"error",Stage:"server_login",Code:"login_failed",Message:"运管站身份验证失败，请联系管理员"}
	switch {
	case errors.Is(err,ErrNotConfigured):
		d.Code,d.Message="not_configured","运管站钉钉免登未启用或未配置，请联系管理员"
	case errors.Is(err,ErrUnmappedUser):
		d.Stage,d.Code,d.Message="user_identity","identity_missing","钉钉未返回可用于企业绑定的用户身份，请检查应用及所属企业"
	case errors.Is(err,ErrUnavailable):
		d.Stage,d.Code,d.Message="approval_store","binding_store_failed","无法保存绑定申请，请联系管理员检查运管站"
	default:
		var f *LoginFailure
		if errors.As(err,&f) {
			d.Stage,d.Code,d.PlatformCode,d.HTTPStatus=f.Stage,f.Code,f.PlatformCode,f.HTTPStatus
			switch f.Stage {
			case "app_token":
				d.Message="运管站无法获取钉钉应用凭证，请管理员检查应用 AppKey/AppSecret、网络及 IP 白名单"
			case "user_identity":
				d.Message="钉钉未通过用户身份验证，请检查所属企业、应用权限或重新免登"
			case "approval_store":
				d.Message="无法保存绑定申请，请联系管理员检查运管站"
			}
			if f.Code=="upstream_timeout" { d.Message="运管站访问钉钉服务超时，请管理员检查服务器网络" }
		}
	}
	return d
}

// CheckConnection tests the currently saved application credentials against DingTalk.
// A fresh authenticator intentionally does not reuse the cached application access token.
func (a *Authenticator) CheckConnection(ctx context.Context) LoginDiagnostic {
	if a==nil || a.managed==nil { return DescribeLoginFailure(ErrNotConfigured) }
	m:=a.managed
	m.mu.Lock()
	state:=m.state
	client:=m.client
	base,userBase:=m.apiBaseURL,m.userInfoBaseURL
	m.mu.Unlock()
	if state.AppKey=="" || state.AppSecret=="" { return DescribeLoginFailure(ErrNotConfigured) }
	test:=&Authenticator{client:client,clientID:state.AppKey,clientSecret:state.AppSecret,apiBaseURL:base,userInfoBaseURL:userBase}
	if _,err:=test.applicationAccessToken(ctx);err!=nil { return DescribeLoginFailure(err) }
	return LoginDiagnostic{State:"ok",Stage:"app_token",Code:"connected",Message:"应用凭据验证成功，运管站可正常获取钉钉应用 accessToken；用户免登仍需真机验证"}
}
