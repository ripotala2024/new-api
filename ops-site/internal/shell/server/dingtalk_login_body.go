package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

const maxDingTalkLoginBody = 4096

type dingTalkBodyFailure struct {
	code string
	message string
}

func loginBodyFailure(code, message string) *dingTalkBodyFailure {
	return &dingTalkBodyFailure{code:code, message:message}
}

// readDingTalkAuthCode supports documented native form bodies and legacy JSON.
// An older native bridge can form-encode an object despite a JSON Content-Type;
// accept only the exact auth_code form in that narrow compatibility case.
// Never use r.FormValue (it also reads URL query parameters), log a body, or
// interpret an arbitrary raw string as an authorization code.
func readDingTalkAuthCode(w http.ResponseWriter, r *http.Request) (string, *dingTalkBodyFailure) {
	r.Body = http.MaxBytesReader(w,r.Body,maxDingTalkLoginBody)
	raw,err:=io.ReadAll(r.Body)
	if err!=nil {
		return "",loginBodyFailure("invalid_auth_body","免登请求体读取失败或超出长度限制，请重新免登")
	}
	body:=bytes.TrimSpace(raw)
	if len(body)==0 {
		return "",loginBodyFailure("empty_auth_body","免登请求体为空，请更新小程序后重新免登")
	}
	contentType:=strings.TrimSpace(r.Header.Get("Content-Type"))
	mediaType:=""
	if contentType!="" {
		var err error
		mediaType,_,err=mime.ParseMediaType(contentType)
		if err!=nil {
			return "",loginBodyFailure("unsupported_auth_content_type","免登请求编码类型无效，请更新小程序")
		}
	}
	if mediaType!="" && mediaType!="application/json" && mediaType!="application/x-www-form-urlencoded" {
		return "",loginBodyFailure("unsupported_auth_content_type","不支持的免登请求编码，请更新小程序")
	}
	var code string
	// Only the exact known single-key form can use legacy mislabel compatibility.
	isForm:=mediaType=="application/x-www-form-urlencoded" ||
		((mediaType=="application/json" || mediaType=="") && bytes.HasPrefix(body,[]byte("auth_code=")))
	if isForm {
		values,err:=url.ParseQuery(string(body))
		if err!=nil || len(values)!=1 || len(values["auth_code"])!=1 {
			return "",loginBodyFailure("invalid_auth_form","免登表单格式无效，请更新小程序后重试")
		}
		code=values["auth_code"][0]
	} else {
		decoder:=json.NewDecoder(bytes.NewReader(body))
		// The endpoint accepts one JSON object with exactly one auth_code string.
		// Explicitly reject duplicate keys, extra fields and trailing content.
		token,err:=decoder.Token()
		if err!=nil || token!=json.Delim('{') {
			return "",loginBodyFailure("invalid_auth_json","免登 JSON 请求体格式无效，请更新小程序后重试")
		}
		if !decoder.More() {
			closeToken,err:=decoder.Token()
			if err!=nil || closeToken!=json.Delim('}') {
				return "",loginBodyFailure("invalid_auth_json","免登 JSON 请求体格式无效，请更新小程序后重试")
			}
			return "",loginBodyFailure("missing_auth_code","免登请求缺少 auth_code，请重新免登")
		}
		key,err:=decoder.Token()
		if err!=nil || key!="auth_code" {
			return "",loginBodyFailure("missing_auth_code","免登请求缺少 auth_code，请重新免登")
		}
		var value *string
		if err=decoder.Decode(&value);err!=nil || value==nil || decoder.More() {
			return "",loginBodyFailure("invalid_auth_json","免登 JSON 请求体格式无效，请更新小程序后重试")
		}
		closeToken,err:=decoder.Token()
		if err!=nil || closeToken!=json.Delim('}') {
			return "",loginBodyFailure("invalid_auth_json","免登 JSON 请求体格式无效，请更新小程序后重试")
		}
		if _,err=decoder.Token();err!=io.EOF {
			return "",loginBodyFailure("invalid_auth_json","免登 JSON 请求体包含多余内容，请重新免登")
		}
		code=*value
	}
	code=strings.TrimSpace(code)
	if code=="" {
		return "",loginBodyFailure("missing_auth_code","钉钉未提交有效的免登授权码，请重新免登")
	}
	// Do not transform or guess the format of an opaque one-time DingTalk code.
	return code,nil
}
