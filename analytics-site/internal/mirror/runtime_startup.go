package mirror

import (
 "encoding/json"
 "errors"
 "flag"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "strconv"
 "time"

 "github.com/QuantumNous/new-api/analytics-site/internal/config"
)

type runtimeCachePolicy struct{AutoWarm bool;WarmDays,HistoryTTL,RollingTTL,SelfTTL int}
func defaultRuntimeCachePolicy()runtimeCachePolicy{return runtimeCachePolicy{true,60,2592000,600,300}}
func readRuntimeCachePolicy(get func(string)string)(p runtimeCachePolicy,err error){
 p=defaultRuntimeCachePolicy()
 raw:=get("ANALYTICS_AUTO_WARM_ENABLED");if raw!=""&&raw!="0"&&raw!="1"{return p,errors.New("invalid ANALYTICS_AUTO_WARM_ENABLED")};p.AutoWarm=raw!="0"
 p.WarmDays,err=envIntFrom(get,"ANALYTICS_HISTORY_WARM_DAYS",60,0,365);if err!=nil{return}
 p.HistoryTTL,err=envIntFrom(get,"ANALYTICS_HISTORY_CACHE_TTL_SECONDS",2592000,60,2592000);if err!=nil{return}
 p.RollingTTL,err=envIntFrom(get,"ANALYTICS_ROLLING_CACHE_TTL_SECONDS",600,30,86400);if err!=nil{return}
 p.SelfTTL,err=envIntFrom(get,"ANALYTICS_SELF_CACHE_TTL_SECONDS",300,30,86400);return
}

func syncConfigValues(c config.Config)map[string]string{
 c=c.WithDefaults()
 return map[string]string{
  "ANALYTICS_SYNC_INTERVAL_SECONDS":strconv.Itoa(c.SyncIntervalSeconds),
  "ANALYTICS_CORRECTION_SECONDS":strconv.Itoa(c.CorrectionSeconds),
  "ANALYTICS_IO_BYTES_PER_SEC":strconv.Itoa(c.IOBytesPerSecond),
  "ANALYTICS_IO_OPS_PER_SEC":strconv.Itoa(c.IOOpsPerSecond),
  "ANALYTICS_DUCKDB_MEMORY_MB":strconv.Itoa(c.DuckDBMemoryMB),
  "ANALYTICS_DUCKDB_THREADS":strconv.Itoa(c.Threads),
  "ANALYTICS_DUCKDB_SPILL_MB":strconv.Itoa(c.DuckDBSpillMB),
 }
}
func(c *runtimeConfig) migrateLegacy(root string)error{
 if c.exists{return nil}
 values:=map[string]string{}
 raw,e:=readSmallBackupFile(filepath.Join(root,"settings.json"),64*1024)
 if e==nil{
  var legacy config.Config
  if json.Unmarshal(raw,&legacy)!=nil||legacy.Validate()!=nil{return errors.New("invalid legacy settings")}
  for k,v:=range syncConfigValues(legacy){if !c.locked[k]{values[k]=v}}
 }else if !errors.Is(e,os.ErrNotExist){return e}
 raw,e=readSmallBackupFile(filepath.Join(root,"currency.json"),64*1024)
 if e==nil{
  var legacy displayCurrency
  if json.Unmarshal(raw,&legacy)!=nil||!validRate(legacy.Rate){return errors.New("invalid legacy currency")}
  if !c.locked["ANALYTICS_CURRENCY_RATE"]{values["ANALYTICS_CURRENCY_RATE"]=strconv.FormatFloat(legacy.Rate,'g',-1,64)}
 }else if !errors.Is(e,os.ErrNotExist){return e}
 effective:=c.effective(values)
 if _,_,e=validateRuntimeValues(effective);e!=nil{return e}
 // Persist a migration marker even if there were no legacy files. A later
 // warehouse restore must not import another machine's legacy settings.
 state:=runtimeState{Current:runtimeRevision{Version:1,At:time.Now().Unix(),Values:values}}
 if e=c.persist(state);e!=nil{return e}
 c.markActive(effective);return nil
}

func validateRuntimeValues(v map[string]string)(Options,config.Config,error){
 for _,f:=range runtimeFields(){
  if !runtimeEditable(f){continue}
  if e:=f.validate(v[f.Key]);e!=nil{return Options{},config.Config{},e}
 }
 o,e:=readOptionsFrom(valueGetter(v));if e!=nil{return o,config.Config{},e}
 cfg,e:=config.LoadFrom(valueLookup(v));if e!=nil{return o,cfg,e}
 sample:=resourceSample()
 if e=validateOrdinaryBudget(configBudget(cfg),sample);e!=nil{return o,cfg,e}
 if o.SelfRanking.Enabled{
  if e=validateEngineBudget(o.SelfRanking.Budget,sample);e!=nil{return o,cfg,e}
  max,_:=budgetCeiling(sample);if max-o.SelfRanking.Budget.MemoryMB<128{return o,cfg,errEngineBudget}
 }
 if o.Mode=="mirror"{if _,e=o.Source.Identity();e!=nil{return o,cfg,e}}
 return o,cfg,nil
}

// Offline maintenance reads the same desired overlay. This runs only before
// command dispatch, never inside a running HTTP server or candidate preview.
func ApplyRuntimeEnvironment()error{
 dir,e:=configDirFromEnv();if e!=nil{return e}
 if _,e=os.Stat(filepath.Join(dir,runtimeConfigName));errors.Is(e,os.ErrNotExist){return nil}else if e!=nil{return e}
 c,e:=readRuntimeConfig(dir,os.LookupEnv);if e!=nil{return e}
 for k,v:=range c.state.Current.Values{if !c.locked[k]{if e=os.Setenv(k,v);e!=nil{return errors.New("invalid saved environment setting")}}}
 return nil
}
func RuntimeConfigCLI(args []string,out io.Writer)error{
 if len(args)==0{return errors.New("config list | config rollback --revision N --ack=offline-config-rollback")}
 c,unlock,e:=openRuntimeConfig();if e!=nil{return e};defer unlock()
 if !c.exists{return errors.New("no persisted runtime configuration")}
 switch args[0]{
 case "list":
  if len(args)!=1{return errors.New("unexpected config list arguments")}
  view:=c.view();view["offline"]=true;delete(view,"active_version");delete(view,"restart_required");return json.NewEncoder(out).Encode(view)
 case "rollback":
  fs:=flag.NewFlagSet("config rollback",flag.ContinueOnError);fs.SetOutput(io.Discard)
  rev:=fs.Uint64("revision",0,"configuration revision")
  ack:=fs.String("ack","","offline-config-rollback")
  if e=fs.Parse(args[1:]);e!=nil||fs.NArg()!=0||*ack!="offline-config-rollback"{return errors.New("stop analytics-site; explicitly acknowledge offline config rollback")}
  old,ok:=c.findRevision(*rev);if !ok{return errors.New("CONFIG_REVISION_NOT_FOUND")}
  v:=cloneValues(old.Values);for k:=range v{if c.locked[k]{delete(v,k)}}
  if _,_,e=validateRuntimeValues(c.effective(v));e!=nil{return e}
  if e=c.persist(c.next(v));e!=nil{return e}
  return json.NewEncoder(out).Encode(map[string]any{"version":c.state.Current.Version,"restart_required":true})
 }
 return fmt.Errorf("unknown config command")
}
