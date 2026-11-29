package mirror

import (
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "net/url"
 "strconv"
 "strings"
)

type pgMaintenanceConfig struct{
 Enabled bool
 AllowSourceRole bool
 Origin,Transport string
}
func readPGMaintenanceConfig(get func(string)string,mode string,insecure bool)(c pgMaintenanceConfig,e error){
 raw:=get("ANALYTICS_PG_MAINTENANCE_ENABLED")
 if raw!=""&&raw!="0"&&raw!="1"{return c,errors.New("invalid ANALYTICS_PG_MAINTENANCE_ENABLED")}
 // Feature availability is separate from permission to execute. A default
 // HTTP mirror deployment may always inspect diagnostics and plans.
 c.Enabled=mode=="mirror"&&raw!="0";c.Origin=strings.TrimSuffix(get("ANALYTICS_PG_MAINTENANCE_ORIGIN"),"/")
 c.Transport=get("ANALYTICS_PG_MAINTENANCE_TRANSPORT")
 if c.Transport==""{c.Transport="verify-full"}
 if c.Transport!="verify-full"&&c.Transport!="trusted-private-network"{return c,errors.New("invalid PG maintenance transport")}
 if c.Origin!=""{
  u,err:=url.Parse(c.Origin)
  if err!=nil||u==nil||u.Scheme!="https"||u.Hostname()==""||u.User!=nil||u.Path!=""||u.RawQuery!=""||u.ForceQuery||u.Fragment!=""{return c,errors.New("PG maintenance requires exact HTTPS origin")}
 }
 shared:=get("ANALYTICS_PG_MAINTENANCE_ALLOW_SOURCE_ROLE")
 if shared!=""&&shared!="0"&&shared!="1"{return c,errors.New("invalid ANALYTICS_PG_MAINTENANCE_ALLOW_SOURCE_ROLE")}
 if shared=="1"&&c.Enabled{
  if raw!="1"||!c.secureEntry(insecure){return c,errors.New("reusing the source role requires explicit PG maintenance enablement and an HTTPS entry")}
  c.AllowSourceRole=true
 }
 // Lack of HTTPS does not prevent startup or disable diagnostics; it fences writes.
 return c,nil
}

func(c pgMaintenanceConfig) secureEntry(insecure bool)bool{return !insecure&&c.Origin!=""}
func(c pgMaintenanceConfig) permitsSourceRole(environment string)bool{return c.Enabled&&c.AllowSourceRole&&environment=="test"}
func validPGMaintenanceAction(action string)bool{return action=="vacuum-analyze"||action=="vacuum"||action=="analyze"}
func validPGMaintenanceID(id string)bool{b,e:=hex.DecodeString(id);return e==nil&&len(b)==16}
func validPGMaintenanceSourceID(id string)bool{
 b,e:=hex.DecodeString(id);return e==nil&&len(b)==32&&strings.ToLower(id)==id
}
type pgMaintenanceRequest struct{
 Action string `json:"action"`
 SourceIdentity string `json:"source_identity"`
 TargetHost string `json:"target_host"`
 TargetPort int `json:"target_port"`
 TargetDatabase string `json:"target_database"`
 TargetSystemID string `json:"target_system_identifier"`
 Environment string `json:"target_environment"`
 Confirmation string `json:"confirmation"`
 User string `json:"username"`
 Password string `json:"password"`
 Stopped bool `json:"stopped"`
 Backup bool `json:"backup_verified"`
 Space bool `json:"disk_wal_verified"`
}
func validPGSystemID(value string)bool{
 id,e:=strconv.ParseUint(value,10,64)
 return e==nil&&id>0&&strconv.FormatUint(id,10)==value
}
func validPGTargetText(value string,max int)bool{
 return value!=""&&len(value)<=max&&strings.TrimSpace(value)==value&&!strings.ContainsAny(value,"\x00\r\n")
}
func(r pgMaintenanceRequest) matchesEndpoint(host string,port uint16,database string)bool{
 return r.TargetHost==host&&r.TargetPort==int(port)&&r.TargetDatabase==database
}
func(r pgMaintenanceRequest) matchesSystem(id string)bool{return validPGSystemID(id)&&r.TargetSystemID==id}
func checkPGMaintenanceSystemID(expected,actual string)error{
 if !validPGSystemID(expected){return errors.New("PG_MAINTENANCE_REVIEW_ID_MISSING")}
 if !validPGSystemID(actual){return errors.New("PG_MAINTENANCE_SYSTEM_ID_UNAVAILABLE")}
 if actual!=expected{return errors.New("PG_MAINTENANCE_TARGET_MISMATCH")}
 return nil
}
func validatePGMaintenanceReviewEvidence(systemID,fingerprint string)error{
 if !validPGSystemID(systemID)||!validPGMaintenanceSourceID(fingerprint){return errors.New("PG_MAINTENANCE_REVIEW_ID_MISSING")}
 return nil
}
func checkPGMaintenanceReviewIdentity(systemID,fingerprint,actualID,actualFingerprint string)error{
 if e:=validatePGMaintenanceReviewEvidence(systemID,fingerprint);e!=nil{return e}
 if e:=checkPGMaintenanceSystemID(systemID,actualID);e!=nil{return e}
 if actualFingerprint!=fingerprint{return errors.New("PG_MAINTENANCE_SOURCE_CHANGED")}
 return nil
}
func(r pgMaintenanceRequest) valid(site string)bool{
 return validPGMaintenanceAction(r.Action)&&validPGMaintenanceSourceID(r.SourceIdentity)&&validPGTargetText(r.TargetHost,255)&&r.TargetPort>=1&&r.TargetPort<=65535&&validPGTargetText(r.TargetDatabase,63)&&validPGSystemID(r.TargetSystemID)&&(r.Environment=="test"||r.Environment=="production")&&r.Confirmation=="MAINTAIN "+site&&r.Stopped&&r.Backup&&r.Space&&len(r.User)>0&&len(r.User)<=63&&strings.TrimSpace(r.User)==r.User&&!strings.ContainsAny(r.User,"\x00\r\n")&&len(r.Password)>0&&len(r.Password)<=4096&&!strings.ContainsRune(r.Password,0)
}
type pgMaintenanceTarget struct{
 Database,Address,DatabaseOID,LogsOID,PostmasterStarted string
 Port,Version int
 Primary,RequestID bool
}
// Live operations compare the entire target including the postmaster
// generation. The audit fingerprint tolerates a PG restart at the same
// address with the same database/table identity during subsequent review.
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
