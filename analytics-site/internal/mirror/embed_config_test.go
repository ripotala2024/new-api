package mirror

import (
 "bytes"
 "context"
 "encoding/base64"
 "encoding/json"
 "errors"
 "strings"
 "testing"
)
func TestRetiredEmbedConfigLoadsOldEncryptedHistoryAndLocks(t *testing.T){
 master:=base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9},32))
 env:=runtimeTestEnv(master);env[embedSecretKey]="old-deployment-secret";env[embedOriginKey]="https://old.example.test"
 env["ANALYTICS_CONFIG_LOCKED"]=embedSecretKey+","+embedOriginKey
 dir:=t.TempDir()
 c,e:=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 // Model an already persisted v1 Portal revision.
 values:=map[string]string{embedSecretKey:"old-persisted-secret",embedOriginKey:"https://old.example.test"}
 if e=c.persist(c.next(values));e!=nil{t.Fatal(e)}
 c,e=readRuntimeConfig(dir,runtimeTestLookup(env));if e!=nil{t.Fatal(e)}
 if c.active[embedSecretKey]!=""||c.active[embedOriginKey]!=""{t.Fatal("retired settings revived")}
 if c.hasPending()||(&runtimeConfig{}).hasPending(){t.Fatal("retired keys triggered false pending restart")}
 raw,e:=json.Marshal(c.view());if e!=nil||strings.Contains(string(raw),"old-persisted-secret")||strings.Contains(string(raw),"old.example.test"){t.Fatal("retired configuration leaked")}
 origin:="https://new.example.test"
 if _,e=c.candidate(c.state.Current.Version,map[string]*string{embedOriginKey:&origin},nil);e==nil{t.Fatal("retired field editable")}
 rate:="7.1"
 changed,e:=c.candidate(c.state.Current.Version,map[string]*string{"ANALYTICS_CURRENCY_RATE":&rate},nil);if e!=nil{t.Fatal(e)}
 if _,ok:=changed[embedSecretKey];ok{t.Fatal("retired override retained")}
 for _,insecure:=range []bool{false,true}{
  s:=&Server{opt:Options{Mode:"mirror",InsecureHTTP:insecure}}
  status:=s.embedConfigurationStatus(c)
  if !status.Available||status.SecureCookies==insecure{t.Fatal("embed availability coupled to cookie policy",status)}
 }
 if (&Server{opt:Options{Mode:"demo"}}).embedConfigurationStatus(c).Available{t.Fatal("demo embedding enabled")}
}
func TestEmbedLocalReplayProbe(t *testing.T){
 calls:=0;var nonce string
 if e:=checkEmbedReplay(context.Background(),func(_ context.Context,k string)(bool,error){calls++;if calls==1{nonce=k;return true,nil};if nonce!=k||!strings.HasPrefix(k,"probe-"){t.Fatal("probe did not reuse isolated nonce")};return false,nil});e!=nil||calls!=2{t.Fatal(e,calls)}
 if e:=checkEmbedReplay(context.Background(),func(context.Context,string)(bool,error){return true,nil});e==nil{t.Fatal("replay accepted")}
 if e:=checkEmbedReplay(context.Background(),func(context.Context,string)(bool,error){return false,errors.New("redis unavailable")});e==nil{t.Fatal("Redis failure accepted")}
}
