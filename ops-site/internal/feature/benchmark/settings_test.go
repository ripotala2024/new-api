package benchmark

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSettingsTestFeature(t *testing.T, envSK string) (*Feature,*http.ServeMux) {
	t.Helper()
	t.Setenv("OPS_SECRET_KEY", strings.Repeat("k",32))
	t.Setenv("OPS_BENCH_SK",envSK)
	db:=newTestDB(t)
	t.Cleanup(func(){_ = db.Close()})
	f:=NewFeature()
	mux:=http.NewServeMux()
	f.Mount(muxRouter{mux:mux,prefix:"/f/benchmark"},shell.Deps{LocalDB:func(string)*sql.DB{return db}})
	require.NotNil(t,f.h)
	t.Cleanup(func(){
		if f.h.r.sched!=nil{f.h.r.sched.StopAll()}
		if f.h.r.recCancel!=nil{f.h.r.recCancel()}
	})
	return f,mux
}

func benchCall(t *testing.T,mux *http.ServeMux,method,path,body string,status int) string {
	t.Helper()
	rec:=httptest.NewRecorder()
	mux.ServeHTTP(rec,httptest.NewRequest(method,"/f/benchmark/api"+path,strings.NewReader(body)))
	require.Equal(t,status,rec.Code,rec.Body.String())
	return rec.Body.String()
}

func TestBenchmarkOnlineSettingsAndEncryptedSK(t *testing.T) {
	f,mux:=newSettingsTestFeature(t,"")
	r:=f.h.r
	get:=func()string{return benchCall(t,mux,http.MethodGet,"/config","",200)}
	initial:=get()
	assert.Contains(t,initial,`"retain_days":7`)
	assert.Contains(t,initial,`"ready":false`)
	assert.Contains(t,initial,`"config_editable":true`)
	require.NotNil(t,r.settings)
	require.NotEmpty(t,r.settings.Models)
	name:=r.settings.Models[0].Name
	globalSK:="sk-test-global-private"
	modelSK:="sk-test-model-private"
	benchCall(t,mux,http.MethodPut,"/config",`{"retain_days":14,"sk":"`+globalSK+`"}`,200)
	assert.True(t,r.ready)
	assert.Equal(t,globalSK,r.cfg.Models[0].APIKey)
	benchCall(t,mux,http.MethodPatch,"/models/"+name,`{"workers":3,"qps":0,"stream":false,"temperature":0,"sk":"`+modelSK+`"}`,200)
	m,err:=r.findModel(name)
	require.NoError(t,err)
	assert.Equal(t,3,m.Workers)
	assert.Equal(t,float64(0),m.QPS)
	assert.False(t,m.Stream)
	assert.Zero(t,m.Temperature)
	assert.Equal(t,modelSK,m.APIKey)
	// 非法修改不得改变运行配置或数据库。
	benchCall(t,mux,http.MethodPatch,"/models/"+name,`{"workers":0}`,400)
	assert.Equal(t,3,r.cfg.Models[0].Workers)
	benchCall(t,mux,http.MethodPost,"/models",`{"name":"new-model","workers":2,"qps":1}`,200)
	benchCall(t,mux,http.MethodPost,"/models",`{"name":"new-model","workers":2,"qps":1}`,400)

	got:=get()
	for _,secret:=range []string{globalSK,modelSK,r.settings.GlobalCipher,r.settings.ModelCiphers[name]}{
		require.NotEmpty(t,secret)
		assert.NotContains(t,got,secret)
	}
	assert.Contains(t,got,`"credential_source":"model"`)
	assert.Contains(t,got,`"credential_source":"global"`)
	assert.Contains(t,got,`"retain_days":14`)
	var raw string
	require.NoError(t,r.db.QueryRow("SELECT config_json FROM bench_config WHERE id=1").Scan(&raw))
	assert.NotContains(t,raw,globalSK)
	assert.NotContains(t,raw,modelSK)
	assert.Contains(t,raw,r.settings.GlobalCipher)
	assert.Contains(t,raw,r.settings.ModelCiphers[name])
	// 不启动额外 runner；从相同 SQLite 重新装载、重新解析模拟重启。
	saved,seed,err:=loadSettings(r.db)
	require.NoError(t,err)
	assert.False(t,seed)
	cfg,err:=resolveSettings(saved,r.lib,r.secret,"")
	require.NoError(t,err)
	assert.Equal(t,14,cfg.Storage.RetainDays)
	assert.Equal(t,modelSK,cfg.Models[0].APIKey)
	assert.Equal(t,globalSK,cfg.Models[1].APIKey)

	// PATCH null 恢复继承；空 SK 清除模型密钥，回落到全局。
	benchCall(t,mux,http.MethodPatch,"/models/"+name,`{"stream":null,"temperature":null,"sk":""}`,200)
	m,err=r.findModel(name)
	require.NoError(t,err)
	assert.Equal(t,r.settings.Defaults.Stream,m.Stream)
	assert.Equal(t,r.settings.Defaults.Temperature,m.Temperature)
	assert.Equal(t,globalSK,m.APIKey)
	benchCall(t,mux,http.MethodDelete,"/models/new-model","",200)
	benchCall(t,mux,http.MethodPut,"/config",`{"sk":""}`,200)
	assert.False(t,r.ready)
	assert.Empty(t,r.cfg.Models[0].APIKey)
	// 配置仍可用，且密钥清除后未自动启动任何模型。
	assert.Contains(t,get(),`"config_editable":true`)
	assert.Empty(t,r.sched.Info())
}

func TestBenchmarkEnvFallbackAndPrune(t *testing.T) {
	f,mux:=newSettingsTestFeature(t,"sk-env-fallback")
	r:=f.h.r
	name:=r.settings.Models[0].Name
	benchCall(t,mux,http.MethodPut,"/config",`{"retain_days":1,"sk":"sk-custom"}`,200)
	benchCall(t,mux,http.MethodPatch,"/models/"+name,`{"sk":"sk-model-custom"}`,200)
	benchCall(t,mux,http.MethodPatch,"/models/"+name,`{"sk":""}`,200)
	assert.Equal(t,"sk-custom",r.cfg.Models[0].APIKey)
	benchCall(t,mux,http.MethodPut,"/config",`{"sk":""}`,200)
	assert.Equal(t,"sk-env-fallback",r.cfg.Models[0].APIKey)
	assert.NotContains(t,benchCall(t,mux,http.MethodGet,"/config","",200),"sk-env-fallback")
	now:=time.Now().UnixMilli()
	_,err:=r.db.Exec("INSERT INTO bench_requests(run_id,model,created_at) VALUES(?,?,?),(?,?,?)",r.runID,name,now-2*86400000,r.runID,name,now)
	require.NoError(t,err)
	require.NoError(t,f.Jobs()[0].Run(t.Context()))
	var count int
	require.NoError(t,r.db.QueryRow("SELECT COUNT(*) FROM bench_requests").Scan(&count))
	assert.Equal(t,1,count)
}

func TestBenchmarkRunningModelPatchRestartsOnlyChangedModel(t *testing.T) {
	f,mux:=newSettingsTestFeature(t,"sk-test")
	r:=f.h.r
	server:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,req *http.Request){
		if req.Header.Get("Authorization")!="Bearer sk-test"{t.Error("unexpected test authorization")}
		w.Header().Set("Content-Type","application/json")
		_,_ = w.Write([]byte(`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`))
	}))
	defer server.Close()
	defer r.sched.StopAll()
	name:=r.settings.Models[0].Name
	patch:=map[string]any{"base_url":server.URL,"workers":1,"qps":1,"stream":false,"prompt_target_tokens":1000,"max_tokens":100}
	raw,_:=json.Marshal(patch)
	benchCall(t,mux,http.MethodPatch,"/models/"+name,string(raw),200)
	benchCall(t,mux,http.MethodPost,"/groups/start",`{"model":"`+name+`"}`,200)
	result:=benchCall(t,mux,http.MethodPatch,"/models/"+name,`{"workers":2,"qps":2}`,200)
	assert.Contains(t,result,`"restarted":true`)
	groups:=r.sched.Info()
	require.Len(t,groups,1)
	assert.Equal(t,2,groups[0].Workers)
	assert.Equal(t,float64(2),groups[0].QPS)
	// retention-only update must not restart the worker group.
	result=benchCall(t,mux,http.MethodPut,"/config",`{"retain_days":9}`,200)
	assert.Contains(t,result,`"restarted_models":[]`)
	require.Len(t,r.sched.Info(),1)
	benchCall(t,mux,http.MethodDelete,"/models/"+name,"",200)
	assert.Empty(t,r.sched.Info())
	assert.Empty(t,r.cfg.Models)
}

func TestBenchmarkCipherAndLegacySnapshotMigration(t *testing.T) {
	key:=strings.Repeat("k",32)
	a,err:=sealSK(key,"global","private-sk")
	require.NoError(t,err)
	b,err:=sealSK(key,"global","private-sk")
	require.NoError(t,err)
	assert.NotEqual(t,a,b)
	assert.NotContains(t,a,"private-sk")
	plain,err:=openSK(key,"global",a)
	require.NoError(t,err)
	assert.Equal(t,"private-sk",plain)
	_,err=openSK(key,"model:other",a)
	require.Error(t,err)
	_,err=openSK(strings.Repeat("x",32),"global",a)
	require.Error(t,err)
	_,err=sealSK("short","global","private-sk")
	require.Error(t,err)
	db:=newTestDB(t)
	defer db.Close()
	_,err=db.Exec("INSERT INTO bench_runs(id,started_at,config_json) VALUES('old',1,?)",`{"Models":[{"Name":"old","APIKey":"old-plain-sk","Workers":3}],"Storage":{"RetainDays":7}}`)
	require.NoError(t,err)
	for _,ddl:=range Migrations(){_,err=db.Exec(ddl);require.NoError(t,err)}
	for _,ddl:=range Migrations(){_,err=db.Exec(ddl);require.NoError(t,err)}
	var raw string
	require.NoError(t,db.QueryRow("SELECT config_json FROM bench_runs WHERE id='old'").Scan(&raw))
	assert.NotContains(t,raw,"old-plain-sk")
	assert.NotContains(t,raw,"APIKey")
	assert.Contains(t,raw,`"Workers":3`)
	assert.Contains(t,raw,`"RetainDays":7`)
}
