package benchmark

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
)

type modelView struct {
	Name string `json:"name"`
	Workers int `json:"workers"`
	QPS float64 `json:"qps"`
	benchParams
	Overrides benchOverrides `json:"overrides"`
	SKConfigured bool `json:"sk_configured"`
	CredentialSource string `json:"credential_source"`
}

func (h *Handler) GetConfig(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	r:=h.r
	views:=[]modelView{}
	result:=map[string]any{"models":views,"run_id":r.runID,"ready":r.ready,"init_err":r.initErr,
		"config_editable":r.settings!=nil&&r.sched!=nil,"env_sk_configured":r.envSK!="",
		"sk_encryption_available":len(r.secret)>=32}
	if r.settings!=nil{
		s:=r.settings
		result["defaults"]=s.Defaults
		result["retain_days"]=s.RetainDays
		result["global_sk_configured"]=s.GlobalCipher!=""
		for _,m:=range s.Models {
			views=append(views,modelView{Name:m.Name,Workers:m.Workers,QPS:m.QPS,
				benchParams:resolveParams(s.Defaults,m.benchOverrides),Overrides:m.benchOverrides,
				SKConfigured:s.ModelCiphers[m.Name]!="",CredentialSource:r.modelCredentialSource(m.Name)})
		}
		result["models"]=views
	}
	if r.lib!=nil{
		cats:=[]string{}
		for name:=range r.lib.ByCategory{cats=append(cats,name)}
		sort.Strings(cats)
		result["available_categories"]=cats
	}
	w.Header().Set("Cache-Control","no-store")
	writeJSON(w,http.StatusOK,result)
}

func decodeConfig(w http.ResponseWriter, req *http.Request, dest any) bool {
	dec:=json.NewDecoder(http.MaxBytesReader(w,req.Body,1<<20))
	dec.DisallowUnknownFields()
	if err:=dec.Decode(dest);err!=nil{writeErr(w,http.StatusBadRequest,"配置请求格式无效");return false}
	var extra any
	if err:=dec.Decode(&extra);err!=io.EOF{writeErr(w,http.StatusBadRequest,"配置请求格式无效");return false}
	return true
}

type defaultsRequest struct {
	Defaults *benchParams `json:"defaults"`
	RetainDays *int `json:"retain_days"`
	SK *string `json:"sk"` // 不传保留，空字符串清除并回落环境变量。
}

func (h *Handler) editable(w http.ResponseWriter) bool {
	if err:=h.r.checkMutable();err!=nil{writeErr(w,http.StatusServiceUnavailable,err.Error());return false}
	return true
}

func (h *Handler) saveAndRespond(w http.ResponseWriter,next *benchSettings,model string) {
	restarted,stopped,err:=h.r.applySettings(next)
	if err!=nil{
		code:=http.StatusBadRequest
		if errors.Is(err,errConfigPersist){code=http.StatusInternalServerError}
		writeErr(w,code,err.Error())
		return
	}
	wasRestarted:=false
	for _,name:=range restarted{if name==model{wasRestarted=true}}
	writeJSON(w,http.StatusOK,map[string]any{"ok":true,"restarted":wasRestarted,"restarted_models":restarted,"stopped_models":stopped})
}

func (h *Handler) SaveConfig(w http.ResponseWriter,req *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.editable(w){return}
	var body defaultsRequest
	if !decodeConfig(w,req,&body){return}
	next:=cloneSettings(h.r.settings)
	if body.Defaults!=nil{next.Defaults=*body.Defaults}
	if body.RetainDays!=nil{next.RetainDays=*body.RetainDays}
	if body.SK!=nil{
		enc,err:=sealSK(h.r.secret,"global",*body.SK)
		if err!=nil{writeErr(w,http.StatusBadRequest,err.Error());return}
		next.GlobalCipher=enc
	}
	h.saveAndRespond(w,next,"")
}

type modelRequest struct {
	benchModel
	SK *string `json:"sk"`
}

func (h *Handler) updateModel(w http.ResponseWriter,req *http.Request,create bool){
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.editable(w){return}
	next:=cloneSettings(h.r.settings)
	idx:=-1
	name:=req.PathValue("name")
	var body modelRequest
	if create{
		body.Workers=1
	}else{
		for i,m:=range next.Models{if m.Name==name{idx=i;body.benchModel=m;break}}
		if idx<0{writeErr(w,http.StatusNotFound,"model not found");return}
	}
	// PATCH 预填已持久化配置；字段缺省保留，覆盖项 null 恢复继承。
	if !decodeConfig(w,req,&body){return}
	if !create&&body.Name!=name{writeErr(w,http.StatusBadRequest,"模型名称不可直接修改，请新增模型");return}
	name=body.Name
	if create{next.Models=append(next.Models,body.benchModel)}else{next.Models[idx]=body.benchModel}
	if body.SK!=nil{
		enc,err:=sealSK(h.r.secret,"model:"+name,*body.SK)
		if err!=nil{writeErr(w,http.StatusBadRequest,err.Error());return}
		if next.ModelCiphers==nil{next.ModelCiphers=map[string]string{}}
		if enc==""{delete(next.ModelCiphers,name)}else{next.ModelCiphers[name]=enc}
	}
	h.saveAndRespond(w,next,name)
}

func (h *Handler) CreateModel(w http.ResponseWriter,req *http.Request){h.updateModel(w,req,true)}
func (h *Handler) PatchModel(w http.ResponseWriter,req *http.Request){h.updateModel(w,req,false)}

func (h *Handler) DeleteModel(w http.ResponseWriter,req *http.Request){
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.editable(w){return}
	next:=cloneSettings(h.r.settings)
	name:=req.PathValue("name")
	for i,m:=range next.Models {
		if m.Name==name{
			next.Models=append(next.Models[:i],next.Models[i+1:]...)
			delete(next.ModelCiphers,name)
			h.saveAndRespond(w,next,name)
			return
		}
	}
	writeErr(w,http.StatusNotFound,"model not found")
}
