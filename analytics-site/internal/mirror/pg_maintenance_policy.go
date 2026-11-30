package mirror

import (
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "strings"
 "strconv"
)

// Every deployment manifest creates the PG superuser as root, and
// maintenance runs with it directly instead of a separately granted role.
const pgMaintenanceUser="root"

type pgMaintenanceConfig struct{
 Enabled bool
 Window uint64
}
// 部署开关控制入口；成功后只有更高编号的维护窗口可以再次执行。
func readPGMaintenanceConfig(get func(string)string,mode string)(c pgMaintenanceConfig,e error){
 raw:=get("ANALYTICS_PG_MAINTENANCE_ENABLED")
 if raw!=""&&raw!="0"&&raw!="1"{return c,errors.New("invalid ANALYTICS_PG_MAINTENANCE_ENABLED")}
 c.Window=1
 if window:=get("ANALYTICS_PG_MAINTENANCE_WINDOW");window!=""{
  n,e:=strconv.ParseUint(window,10,53)
  if e!=nil||n==0{return c,errors.New("invalid ANALYTICS_PG_MAINTENANCE_WINDOW")}
  c.Window=n
 }
 c.Enabled=mode=="mirror"&&raw=="1"
 return c,nil
}

func validPGMaintenanceAction(action string)bool{return action=="vacuum-analyze"||action=="vacuum"||action=="analyze"}
func validPGMaintenanceID(id string)bool{b,e:=hex.DecodeString(id);return e==nil&&len(b)==16}
func validPGMaintenanceSourceID(id string)bool{
 b,e:=hex.DecodeString(id);return e==nil&&len(b)==32&&strings.ToLower(id)==id
}
type pgMaintenanceRequest struct{
 Action string `json:"action"`
 SourceIdentity string `json:"source_identity"`
 Password string `json:"password"`
 Stopped bool `json:"stopped"`
 Backup bool `json:"backup_verified"`
 Space bool `json:"disk_wal_verified"`
}
func(r pgMaintenanceRequest) valid(sharedCredentials bool)bool{
 return validPGMaintenanceAction(r.Action)&&validPGMaintenanceSourceID(r.SourceIdentity)&&r.Stopped&&r.Backup&&r.Space&&(sharedCredentials||len(r.Password)>0)&&len(r.Password)<=4096&&!strings.ContainsRune(r.Password,0)
}
type pgMaintenanceTarget struct{
 Database,Address,DatabaseOID,LogsOID,PostmasterStarted string
 Port,Version int
 Primary,RequestID bool
}
// Live operations compare the entire target including the postmaster
// generation. The recorded fingerprint omits it so the asynchronous run can
// be matched against what admission verified.
func(v pgMaintenanceTarget) fingerprint()string{v.PostmasterStarted="";b,_:=json.Marshal(v);h:=sha256.Sum256(b);return hex.EncodeToString(h[:])}
func pgMaintenanceCommands(action string)[]string{
 switch action{case "vacuum-analyze":return []string{"vacuum","analyze"};case "vacuum":return []string{"vacuum"};case "analyze":return []string{"analyze"}}
 return nil
}
func pgMaintenanceSQL(phase string)[]string{
 switch phase{
 case "vacuum":return []string{"SET statement_timeout = '30min'","SET vacuum_cost_delay = '10ms'","SET vacuum_cost_limit = 100","SET maintenance_work_mem = '64MB'","VACUUM (PARALLEL 0, TRUNCATE FALSE) public.logs"}
 case "analyze":return []string{"SET statement_timeout = '90s'","SET vacuum_cost_delay = '10ms'","SET vacuum_cost_limit = 100","ANALYZE public.logs (request_id)"}
 }
 return nil
}
