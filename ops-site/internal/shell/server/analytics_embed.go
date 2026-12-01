package server

import (
 "crypto/hmac"
 "crypto/rand"
 "crypto/sha256"
 "encoding/base64"
 "encoding/hex"
 "encoding/json"
 "net/http"
 "net/url"
 "os"
 "strings"
 "time"
)
const analyticsEmbedAudience="analytics-embed-v1"
func(s *Server) analyticsEmbed(w http.ResponseWriter,r *http.Request){
 w.Header().Set("Cache-Control","no-store")
 w.Header().Set("Referrer-Policy","no-referrer")
 // The existing gate authenticates the operator. Initially issue all-warehouse
 // read access only to the environment super-admin, not station-limited RBAC users.
 user:=s.currentUser(r);if !s.isSuperAdmin(user){http.Error(w,"forbidden",http.StatusForbidden);return}
 secret:=os.Getenv("OPS_ANALYTICS_EMBED_SKEY_SECRET")
 target,e:=url.Parse(strings.TrimSuffix(os.Getenv("OPS_ANALYTICS_EMBED_URL"),"/"))
 if len(secret)<32||e!=nil||target==nil||target.Scheme!="https"||target.Hostname()==""||target.User!=nil||target.Path!=""||target.RawQuery!=""||target.ForceQuery||target.Fragment!=""{http.Error(w,"analytics embedding not configured",http.StatusServiceUnavailable);return}
 page:=r.URL.Query().Get("page");if page==""{page="overview"}
 if page!="overview"&&page!="logs"&&page!="rank"&&page!="bills"{http.Error(w,"invalid analytics page",http.StatusBadRequest);return}
 var nonce [16]byte;if _,e=rand.Read(nonce[:]);e!=nil{http.Error(w,"ticket unavailable",503);return}
 claims:=map[string]any{"aud":analyticsEmbedAudience,"sub":user,"page":page,"nonce":hex.EncodeToString(nonce[:]),"exp":time.Now().Add(90*time.Second).Unix()}
 raw,e:=json.Marshal(claims);if e!=nil{http.Error(w,"ticket unavailable",503);return}
 body:=base64.RawURLEncoding.EncodeToString(raw);mac:=hmac.New(sha256.New,[]byte(secret));mac.Write([]byte(analyticsEmbedAudience+"|"+body))
 ticket:=body+"."+base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
 target.Path="/";target.RawQuery=url.Values{"embed":{"1"},"page":{page}}.Encode()
 // Fragment stays out of reverse-proxy access logs and Referer headers.
 target.Fragment=url.Values{"skey":{ticket}}.Encode()
 http.Redirect(w,r,target.String(),http.StatusSeeOther)
}
