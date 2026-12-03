// Package logcontract is an offline SQL compatibility contract for existing
// New API log-list filters. It does not provide a server, authenticate users,
// query PostgreSQL or implement production pagination/aggregation.
package logcontract

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type Scope struct {
	// Must be constructed by a trusted caller in future. Never take from UI.
	Role string
	UserID int64
}
type Window struct { Start, EndExclusive int64 }
type Plan struct {
	Relation string
	Predicate string
	Args []any
	Order string
}
type category struct {
	table, timeColumn string
	admin, self map[string]string
}

var categories=map[string]category{
	"common":{"log_header","created_at",
		map[string]string{"username":"like","user_id":"int","model_name":"like","token_name":"eq","token_id":"int","group_name":"eq","channel_id":"int","channel_name":"like","request_id":"eq","upstream_request_id":"eq","ip":"eq","stream_status":"stream","type":"type"},
		map[string]string{"model_name":"like","token_name":"eq","group_name":"eq","request_id":"eq","upstream_request_id":"eq","stream_status":"stream","type":"type"}},
	"login":{"login_header","created_at",
		map[string]string{"username":"like","user_id":"int","login_method":"eq","ip":"eq"},
		map[string]string{"login_method":"eq","ip":"eq"}},
	"drawing":{"drawing_header","submit_time",
		map[string]string{"mj_id":"eq","user_id":"int","channel_id":"int","channel_name":"eq","channel_name":"like"},
		map[string]string{"mj_id":"eq"}},
	"task":{"task_header","submit_time",
		map[string]string{"task_id":"eq","user_id":"int","username":"like","platform":"eq","status":"eq","action":"eq","channel_id":"int","channel_name":"like"},
		map[string]string{"task_id":"eq","platform":"eq","status":"eq","action":"eq"}},
}

// Matches PostgreSQL model/token.go sanitizeLikePattern and validateLikePattern
// for fields which explicitly enable LIKE. Underscores are literal.
func pattern(value string)(string,error){
	s:=strings.ReplaceAll(strings.ReplaceAll(value,"!","!!"),"_","!_")
	if strings.Contains(s,"%%")||strings.Count(s,"%")>2||len(strings.ReplaceAll(s,"%",""))<2{
		return "",errors.New("invalid LIKE pattern")
	}
	return s,nil
}

func Build(kind string,scope Scope,window Window,filters map[string]string)(Plan,error){
	var result Plan
	c,ok:=categories[kind]
	if !ok{return result,errors.New("unknown log category")}
	if window.Start<0||window.EndExclusive<=window.Start{return result,errors.New("invalid half-open window")}
	if scope.Role!="admin"&&scope.Role!="self"{return result,errors.New("unknown authorization scope")}
	if scope.Role=="self"&&scope.UserID<=0{return result,errors.New("self scope requires trusted user id")}
	result.Relation=c.table
	where:=[]string{c.timeColumn+" >= ?",c.timeColumn+" < ?"}
	result.Args=[]any{window.Start,window.EndExclusive}
	allowed:=c.admin
	result.Order="id DESC"
	if scope.Role=="self"{
		where=append(where,"user_id = ?");result.Args=append(result.Args,scope.UserID);allowed=c.self
	}else if kind=="common"||kind=="login"{result.Order="created_at DESC, id DESC"}
	if kind=="common"{
		// Unified login is independent of legacy type 7. UI all means not 7.
		where=append(where,"type <> 7")
	}
	keys:=make([]string,0,len(filters))
	for k:=range filters{keys=append(keys,k)}
	sort.Strings(keys)
	for _,k:=range keys{
		value:=filters[k]
		op,ok:=allowed[k]
		if !ok{return Plan{},fmt.Errorf("filter %q unavailable for category/scope",k)}
		if value==""{continue}
		switch op{
		case "eq":
			where=append(where,k+" = ?");result.Args=append(result.Args,value)
		case "like":
			if strings.Contains(value,"%"){
				v,err:=pattern(value);if err!=nil{return Plan{},err}
				where=append(where,k+" LIKE ? ESCAPE '!'");result.Args=append(result.Args,v)
			}else{where=append(where,k+" = ?");result.Args=append(result.Args,value)}
		case "int","type":
			n,err:=strconv.ParseInt(value,10,64);if err!=nil||n<0{return Plan{},errors.New("invalid numeric filter")}
			if n==0{continue}
			if op=="type"&&n>6{return Plan{},errors.New("unsupported common log type; use login category")}
			where=append(where,k+" = ?");result.Args=append(result.Args,n)
		case "stream":
			if value!="error"{return Plan{},errors.New("unsupported stream filter")}
			// Original source uses materialized stream_error, NULL excluded.
			where=append(where,"stream_error = TRUE")
		}
	}
	result.Predicate=strings.Join(where," AND ")
	return result,nil
}
