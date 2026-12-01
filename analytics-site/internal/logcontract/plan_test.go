package logcontract

import (
	"database/sql"
	"reflect"
	"testing"

	_ "github.com/duckdb/duckdb-go/v2"
)

func TestFixtureListParity(t *testing.T){
	db,err:=sql.Open("duckdb","");if err!=nil{t.Fatal(err)};defer db.Close()
	db.SetMaxOpenConns(1)
	for _,q:=range []string{
		"SET threads=1",
		"SET memory_limit='400MB'",
		"CREATE TABLE log_header(id BIGINT,user_id BIGINT,created_at BIGINT,type INTEGER,username VARCHAR,model_name VARCHAR,token_name VARCHAR,group_name VARCHAR,channel_id BIGINT,request_id VARCHAR,upstream_request_id VARCHAR,ip VARCHAR,stream_error BOOLEAN)",
		"INSERT INTO log_header VALUES (1,1,101,2,'alice','m_a','t','g',2,'r','u','ip',true),(2,2,101,5,'bob','mXa','t','g',2,'r','u','ip',NULL),(3,1,100,1,'alice','m_a','t','g',2,'r','u','ip',NULL),(4,1,102,7,'alice','m_a','t','g',2,'r','u','ip',NULL),(5,1,103,2,'alice','m_a','t','g',2,'r','u','ip',false),(6,1,100,6,'alice','m_a','t','g',2,'r','u','ip',NULL)",
		"CREATE TABLE login_header(id BIGINT,user_id BIGINT,created_at BIGINT,username VARCHAR,login_method VARCHAR,ip VARCHAR)",
		"INSERT INTO login_header VALUES (1,1,102,'alice','password','ip'),(2,2,101,'bob','password','ip')",
		"CREATE TABLE drawing_header(id BIGINT,user_id BIGINT,submit_time BIGINT,mj_id VARCHAR,channel_id BIGINT)",
		"INSERT INTO drawing_header VALUES (1,1,100,'mj',2),(2,2,100,'mj',2)",
		"CREATE TABLE task_header(id BIGINT,user_id BIGINT,submit_time BIGINT,task_id VARCHAR,platform VARCHAR,status VARCHAR,action VARCHAR,channel_id BIGINT)",
		"INSERT INTO task_header VALUES (1,1,101,'task','p','SUCCESS','video',2),(2,2,101,'task','p','SUCCESS','video',2)",
	}{if _,err=db.Exec(q);err!=nil{t.Fatal(err)}}
	admin:=Scope{Role:"admin"};self:=Scope{Role:"self",UserID:1};w:=Window{Start:100,EndExclusive:103}
	cases:=[]struct{category string;scope Scope;filters map[string]string;ids []int64}{
		{"common",admin,nil,[]int64{2,1,6,3}},
		{"common",self,nil,[]int64{6,3,1}},
		{"common",admin,map[string]string{"model_name":"%m_a%"},[]int64{1,6,3}},
		{"common",admin,map[string]string{"stream_status":"error","type":"2"},[]int64{1}},
		{"common",self,map[string]string{"upstream_request_id":"u","token_name":"t"},[]int64{6,3,1}},
		{"login",admin,map[string]string{"login_method":"password"},[]int64{1,2}},
		{"login",self,map[string]string{"ip":"ip"},[]int64{1}},
		{"drawing",self,map[string]string{"mj_id":"mj"},[]int64{1}},
		{"task",self,map[string]string{"status":"SUCCESS","task_id":"task"},[]int64{1}},
		{"task",admin,map[string]string{"action":"video","channel_id":"2"},[]int64{2,1}},
	}
	for _,tc:=range cases{
		p,err:=Build(tc.category,tc.scope,w,tc.filters);if err!=nil{t.Fatal(err)}
		rows,err:=db.Query("SELECT id FROM "+p.Relation+" WHERE "+p.Predicate+" ORDER BY "+p.Order,p.Args...)
		if err!=nil{t.Fatal(err)}
		var got []int64
		for rows.Next(){var id int64;if err=rows.Scan(&id);err!=nil{rows.Close();t.Fatal(err)};got=append(got,id)}
		err=rows.Err();rows.Close();if err!=nil{t.Fatal(err)}
		if !reflect.DeepEqual(got,tc.ids){t.Fatalf("%s %s: got %v want %v",tc.category,tc.scope.Role,got,tc.ids)}
	}
}

func TestFailClosed(t *testing.T){
	w:=Window{0,100}
	cases:=[]struct{scope Scope;filters map[string]string}{
		{Scope{Role:"unknown"},nil},
		{Scope{Role:"self"},nil},
		{Scope{Role:"self",UserID:1},map[string]string{"username":"bob"}},
		{Scope{Role:"self",UserID:1},map[string]string{"user_id":"2"}},
		{Scope{Role:"admin"},map[string]string{"model_name":"%%"}},
		{Scope{Role:"admin"},map[string]string{"model_name":"%x%"}},
		{Scope{Role:"admin"},map[string]string{"type":"7"}},
	}
	for _,tc:=range cases{if _,err:=Build("common",tc.scope,w,tc.filters);err==nil{t.Fatalf("unsafe contract accepted: %+v",tc)}}
}
