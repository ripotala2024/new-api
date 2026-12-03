package benchmark

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/feature/benchmark/internal/prompts"
	"gopkg.in/yaml.v3"
)

// 全局默认值与模型覆盖分开保存：nil 表示继承，false/0 是显式值。
type benchParams struct {
	BaseURL string `json:"base_url"`
	TimeoutSec int `json:"timeout_sec"`
	Stream bool `json:"stream"`
	PromptTargetTokens int `json:"prompt_target_tokens"`
	MaxTokens int `json:"max_tokens"`
	Temperature float64 `json:"temperature"`
	Categories []string `json:"categories"`
}

type benchOverrides struct {
	BaseURL *string `json:"base_url,omitempty" yaml:"base_url"`
	TimeoutSec *int `json:"timeout_sec,omitempty" yaml:"-"`
	Stream *bool `json:"stream,omitempty" yaml:"stream"`
	PromptTargetTokens *int `json:"prompt_target_tokens,omitempty" yaml:"prompt_target_tokens"`
	MaxTokens *int `json:"max_tokens,omitempty" yaml:"max_tokens"`
	Temperature *float64 `json:"temperature,omitempty" yaml:"temperature"`
	Categories *[]string `json:"categories,omitempty" yaml:"categories"`
}

type benchModel struct {
	Name string `json:"name" yaml:"name"`
	Workers int `json:"workers" yaml:"workers"`
	QPS float64 `json:"qps" yaml:"qps"`
	benchOverrides `yaml:",inline"`
}

type benchSettings struct {
	Defaults benchParams `json:"defaults"`
	RetainDays int `json:"retain_days"`
	Models []benchModel `json:"models"`
	GlobalCipher string `json:"global_cipher,omitempty"`
	ModelCiphers map[string]string `json:"model_ciphers,omitempty"`
}

func seedSettings() (*benchSettings,error) {
	raw, err := assetsFS.ReadFile("assets/config.yaml")
	if err != nil { return nil, err }
	var seed struct {
		Defaults config.Defaults `yaml:"defaults"`
		Storage config.Storage `yaml:"storage"`
		Models []struct {
			Name string `yaml:"name"`
			Workers int `yaml:"workers"`
			QPS float64 `yaml:"qps"`
			BaseURL *string `yaml:"base_url"`
			Timeout *time.Duration `yaml:"timeout"`
			Stream *bool `yaml:"stream"`
			PromptTargetTokens *int `yaml:"prompt_target_tokens"`
			MaxTokens *int `yaml:"max_tokens"`
			Temperature *float64 `yaml:"temperature"`
			Categories *[]string `yaml:"categories"`
		} `yaml:"models"`
	}
	if err = yaml.Unmarshal(raw,&seed); err != nil { return nil, err }
	d := seed.Defaults
	s := &benchSettings{Defaults:benchParams{
		BaseURL:d.BaseURL, TimeoutSec:int(d.Timeout/time.Second), Stream:d.Stream,
		PromptTargetTokens:d.PromptTargetTokens, MaxTokens:d.MaxTokens,
		Temperature:d.Temperature, Categories:d.Categories,
	}, RetainDays:seed.Storage.RetainDays, Models:[]benchModel{}}
	if s.RetainDays == 0 { s.RetainDays=7 }
	for _, rawModel := range seed.Models {
		m := benchModel{Name:rawModel.Name, Workers:rawModel.Workers, QPS:rawModel.QPS,
			benchOverrides:benchOverrides{BaseURL:rawModel.BaseURL,Stream:rawModel.Stream,
				PromptTargetTokens:rawModel.PromptTargetTokens,MaxTokens:rawModel.MaxTokens,
				Temperature:rawModel.Temperature,Categories:rawModel.Categories}}
		if rawModel.Timeout != nil { sec := int(*rawModel.Timeout/time.Second); m.TimeoutSec=&sec }
		s.Models=append(s.Models,m)
	}
	return s,nil
}

func loadSettings(db *sql.DB) (*benchSettings,bool,error) {
	var raw string
	err := db.QueryRow("SELECT config_json FROM bench_config WHERE id=1").Scan(&raw)
	if errors.Is(err,sql.ErrNoRows) {
		s, e := seedSettings()
		return s,true,e
	}
	if err != nil { return nil,false,err }
	var s benchSettings
	if err=json.Unmarshal([]byte(raw),&s); err!=nil { return nil,false,errors.New("压测配置损坏") }
	return &s,false,nil
}

func saveSettings(db *sql.DB, s *benchSettings) error {
	raw,err:=json.Marshal(s)
	if err!=nil { return err }
	_,err=db.Exec(`INSERT INTO bench_config(id,config_json) VALUES(1,?)
		ON CONFLICT(id) DO UPDATE SET config_json=excluded.config_json`,string(raw))
	return err
}

func cloneSettings(s *benchSettings) *benchSettings {
	raw,_:=json.Marshal(s)
	var copy benchSettings
	_ = json.Unmarshal(raw,&copy)
	return &copy
}

func settingsAEAD(secret string) (cipher.AEAD,error) {
	if len(secret)<32 { return nil,errors.New("OPS_SECRET_KEY 必须设置且不少于 32 字节，才能保存或读取 SK") }
	// 用独立域派生子密钥，避免与其他模块共用 GCM 密钥。
	key:=sha256.Sum256([]byte("ops-site/benchmark/v1:"+secret))
	block,err:=aes.NewCipher(key[:])
	if err!=nil {return nil,err}
	return cipher.NewGCM(block)
}

func sealSK(secret, scope, plain string) (string,error) {
	if plain=="" {return "",nil}
	if len(plain)>4096 || strings.IndexFunc(plain,unicode.IsControl)>=0 {
		return "",errors.New("SK 格式无效")
	}
	a,err:=settingsAEAD(secret)
	if err!=nil{return "",err}
	nonce:=make([]byte,a.NonceSize())
	if _,err=io.ReadFull(rand.Reader,nonce);err!=nil{return "",err}
	return base64.RawStdEncoding.EncodeToString(a.Seal(nonce,nonce,[]byte(plain),[]byte(scope))),nil
}

func openSK(secret, scope, encrypted string) (string,error) {
	if encrypted=="" {return "",nil}
	a,err:=settingsAEAD(secret)
	if err!=nil{return "",err}
	raw,err:=base64.RawStdEncoding.DecodeString(encrypted)
	if err!=nil||len(raw)<a.NonceSize(){return "",errors.New("压测 SK 密文无效")}
	plain,err:=a.Open(nil,raw[:a.NonceSize()],raw[a.NonceSize():],[]byte(scope))
	if err!=nil{return "",errors.New("压测 SK 解密失败，请核对 OPS_SECRET_KEY")}
	return string(plain),nil
}

func resolveParams(d benchParams,o benchOverrides) benchParams {
	if o.BaseURL!=nil {d.BaseURL=*o.BaseURL}
	if o.TimeoutSec!=nil {d.TimeoutSec=*o.TimeoutSec}
	if o.Stream!=nil {d.Stream=*o.Stream}
	if o.PromptTargetTokens!=nil {d.PromptTargetTokens=*o.PromptTargetTokens}
	if o.MaxTokens!=nil {d.MaxTokens=*o.MaxTokens}
	if o.Temperature!=nil {d.Temperature=*o.Temperature}
	if o.Categories!=nil {d.Categories=*o.Categories}
	return d
}

func validateParams(p benchParams, lib *prompts.Library) error {
	u,err:=url.Parse(p.BaseURL)
	if err!=nil||u==nil||(u.Scheme!="http"&&u.Scheme!="https")||u.Hostname()==""||u.User!=nil||u.RawQuery!=""||u.ForceQuery||u.Fragment!="" {
		return errors.New("Base URL 必须为不含凭证、查询参数或片段的 HTTP(S) 地址")
	}
	if p.TimeoutSec<1||p.TimeoutSec>3600 {return errors.New("超时需在 1–3600 秒之间")}
	if p.PromptTargetTokens<1000||p.PromptTargetTokens>2000000 {return errors.New("Prompt 目标 Token 需在 1000–2000000 之间")}
	if p.MaxTokens<100||p.MaxTokens>2000000 {return errors.New("最大输出 Token 需在 100–2000000 之间")}
	if math.IsNaN(p.Temperature)||math.IsInf(p.Temperature,0)||p.Temperature<0||p.Temperature>2 {return errors.New("Temperature 需在 0–2 之间")}
	if len(p.Categories)==0 {return errors.New("至少选择一个题库类目")}
	for _,c:=range p.Categories {if _,ok:=lib.ByCategory[c];!ok{return errors.New("存在未知题库类目")}}
	return nil
}

func resolveSettings(s *benchSettings, lib *prompts.Library, secret, envSK string) (*config.Config,error) {
	if s.RetainDays<1||s.RetainDays>365{return nil,errors.New("保留天数需在 1–365 之间")}
	if err:=validateParams(s.Defaults,lib);err!=nil{return nil,err}
	global,err:=openSK(secret,"global",s.GlobalCipher)
	if err!=nil{return nil,err}
	if global=="" {global=envSK}
	cfg:=&config.Config{Models:[]config.Model{},Storage:config.Storage{RetainDays:s.RetainDays}}
	seen:=map[string]bool{}
	for _,m:=range s.Models {
		if strings.TrimSpace(m.Name)==""||m.Name!=strings.TrimSpace(m.Name)||len(m.Name)>200||strings.IndexFunc(m.Name,unicode.IsControl)>=0||seen[m.Name]{return nil,errors.New("模型名称为空、重复或格式无效")}
		seen[m.Name]=true
		if m.Workers<1||m.Workers>1024||math.IsNaN(m.QPS)||math.IsInf(m.QPS,0)||m.QPS<0||m.QPS>10000{return nil,errors.New("Workers 需在 1–1024 之间，QPS 需在 0–10000 之间")}
		p:=resolveParams(s.Defaults,m.benchOverrides)
		if err:=validateParams(p,lib);err!=nil{return nil,err}
		sk,err:=openSK(secret,"model:"+m.Name,s.ModelCiphers[m.Name])
		if err!=nil{return nil,err}
		if sk==""{sk=global}
		cfg.Models=append(cfg.Models,config.Model{
			Name:m.Name, Workers:m.Workers, QPS:m.QPS, Stream:p.Stream,
			BaseURL:p.BaseURL, Timeout:time.Duration(p.TimeoutSec)*time.Second,
			PromptTargetTokens:p.PromptTargetTokens, MaxTokens:p.MaxTokens,
			Temperature:p.Temperature, Categories:p.Categories, APIKey:sk,
		})
	}
	return cfg,nil
}

// 配置已持久化后才替换运行态；只停止并重启配置真正变化的运行中模型。
var errConfigPersist = errors.New("保存压测配置失败")

func (r *runner) applySettings(next *benchSettings) ([]string,[]string,error) {
	if r.lib==nil||r.sched==nil{return nil,nil,errors.New("压测运行环境未初始化")}
	cfg,err:=resolveSettings(next,r.lib,r.secret,r.envSK)
	if err!=nil{return nil,nil,err}
	if err=saveSettings(r.db,next);err!=nil{return nil,nil,errConfigPersist}
	return r.installSettings(next,cfg)
}

// 在旧配置被清除或模型被删除时，不启动任何新压测任务。
func (r *runner) installSettings(next *benchSettings,cfg *config.Config) ([]string,[]string,error) {
	restarted,stopped:=[]string{},[]string{}
	oldModels:=map[string]config.Model{}
	if r.cfg!=nil{for _,m:=range r.cfg.Models{oldModels[m.Name]=m}}
	newModels:=map[string]config.Model{}
	for _,m:=range cfg.Models{newModels[m.Name]=m}
	running:=map[string]bool{}
	for _,g:=range r.sched.Info(){running[g.Model]=true}
	for name,old:=range oldModels{
		m,ok:=newModels[name]
		if ok && sameModel(old,m){continue}
		if running[name]{r.sched.Stop(name);stopped=append(stopped,name)}
		if c:=r.clients[name];c!=nil{c.CloseIdleConnections()}
		delete(r.clients,name)
	}
	r.settings,r.cfg=next,cfg
	r.ready=false
	r.initErr="未配置可用压测 SK 或模型；可在页面修改配置"
	for _,m:=range cfg.Models{
		if m.APIKey==""{continue}
		r.ready=true
		r.initErr=""
		if r.clients[m.Name]==nil{
			r.clients[m.Name]=newBenchClient(m)
			if running[m.Name]{r.sched.Start(context.Background(),m,r.clients[m.Name]);restarted=append(restarted,m.Name)}
		}
	}
	return restarted,stopped,nil
}

func (r *runner) modelCredentialSource(name string) string {
	if r.settings.ModelCiphers[name]!="" {return "model"}
	if r.settings.GlobalCipher!="" {return "global"}
	if r.envSK!="" {return "env"}
	return "missing"
}

func (r *runner) checkMutable() error {
	if r.settings==nil||r.lib==nil||r.sched==nil{return fmt.Errorf("压测配置不可用：%s",r.initErr)}
	return nil
}
