package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadDingTalkAuthCode(t *testing.T) {
	code:="opaque+one-time/=%&code"
	form:=url.Values{"auth_code":{code}}.Encode()
	tests:=[]struct{
		name string
		contentType string
		body string
		wantCode string
		wantError string
	}{
		{"native form","application/x-www-form-urlencoded",form,code,""},
		{"native form charset","application/x-www-form-urlencoded; charset=UTF-8",form,code,""},
		{"old native bridge mislabel","application/json",form,code,""},
		{"legacy JSON","application/json",`{"auth_code":"opaque+one-time/=%&code"}`,code,""},
		{"legacy no header","",`{"auth_code":"code"}`,"code",""},
		{"empty","application/json","","","empty_auth_body"},
		{"blank","application/x-www-form-urlencoded","auth_code=+++","","missing_auth_code"},
		{"missing JSON code","application/json","{}","","missing_auth_code"},
		{"invalid JSON","application/json","{","","invalid_auth_json"},
		{"object stringified by bridge","application/json","[object Object]","","invalid_auth_json"},
		{"duplicate JSON","application/json",`{"auth_code":"one","auth_code":"two"}`,"","invalid_auth_json"},
		{"extra JSON","application/json",`{"auth_code":"one","extra":"two"}`,"","invalid_auth_json"},
		{"null JSON","application/json",`{"auth_code":null}`,"","invalid_auth_json"},
		{"trailing JSON","application/json",`{"auth_code":"one"} {}`,"","invalid_auth_json"},
		{"duplicate form","application/x-www-form-urlencoded","auth_code=one&auth_code=two","","invalid_auth_form"},
		{"extra form","application/json","auth_code=one&unexpected=two","","invalid_auth_form"},
		{"invalid percent escape","application/x-www-form-urlencoded","auth_code=%ZZ","","invalid_auth_form"},
		{"unsupported encoding","text/plain","auth_code=one","","unsupported_auth_content_type"},
		{"oversize","application/x-www-form-urlencoded","auth_code="+strings.Repeat("a",maxDingTalkLoginBody),"","invalid_auth_body"},
	}
	for _,tt:=range tests {
		t.Run(tt.name,func(t *testing.T){
			// Query values must not be accepted as credentials, even if body is missing.
			req:=httptest.NewRequest(http.MethodPost,"/api/dingtalk/miniapp/login?auth_code=query-only",strings.NewReader(tt.body))
			if tt.contentType!=""{req.Header.Set("Content-Type",tt.contentType)}
			got,failure:=readDingTalkAuthCode(httptest.NewRecorder(),req)
			require.Equal(t,tt.wantCode,got)
			if tt.wantError=="" {require.Nil(t,failure);return}
			require.NotNil(t,failure)
			require.Equal(t,tt.wantError,failure.code)
		})
	}
}
