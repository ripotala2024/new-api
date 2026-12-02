package mirror

import (
 "crypto/hmac"
 "crypto/rand"
 "crypto/sha256"
 "encoding/base64"
 "encoding/hex"
 "encoding/json"
 "errors"
 "net/http"
 "net/url"
 "os"
 "strconv"
 "strings"
 "time"
)

const embedCookie="analytics_embed_session"
const embedAudience="analytics-embed-v1"
type EmbedConfig struct{Secret,ParentOrigin string}
type embedClaims struct{
 Audience string `json:"aud"`
 Subject string `json:"sub"`
 Page string `json:"page"`
 Nonce string `json:"nonce"`
 Expires int64 `json:"exp"`
}
func embedPage(p string)bool{return p=="overview"||p=="logs"||p=="rank"}
func readEmbedConfig(insecure bool)(EmbedConfig,error){return readEmbedConfigFrom(os.Getenv,insecure)}
func readEmbedConfigFrom(get func(string)string,insecure bool)(EmbedConfig,error){
 c:=EmbedConfig{Secret:get("ANALYTICS_EMBED_SKEY_SECRET"),ParentOrigin:strings.TrimSuffix(get("ANALYTICS_EMBED_PARENT_ORIGIN"),"/")}
 if c.Secret==""&&c.ParentOrigin==""{return c,nil}
 u,e:=url.Parse(c.ParentOrigin)
 if len(c.Secret)<32||insecure||e!=nil||u==nil||u.Scheme!="https"||u.Hostname()==""||u.User!=nil||u.Path!=""||u.RawQuery!=""||u.ForceQuery||u.Fragment!=""||strings.ContainsAny(c.ParentOrigin," \t\r\n;,'\""){return EmbedConfig{},errors.New("embedding requires a dedicated >=32-byte secret, HTTPS parent origin and secure HTTP cookies")}
 return c,nil
}
func verifyEmbedTicket(raw string,c EmbedConfig,now time.Time)(embedClaims,error){
 var claims embedClaims
 invalid:=errors.New("invalid or expired embed SKey")
 if len(c.Secret)<32||len(raw)>4096{return claims,invalid}
 body,sig,ok:=strings.Cut(raw,".");if !ok{return claims,invalid}
 given,e:=base64.RawURLEncoding.DecodeString(sig);if e!=nil{return claims,invalid}
 mac:=hmac.New(sha256.New,[]byte(c.Secret));mac.Write([]byte(embedAudience+"|"+body))
 if !hmac.Equal(given,mac.Sum(nil)){return claims,invalid}
 b,e:=base64.RawURLEncoding.DecodeString(body)
 if e!=nil||json.Unmarshal(b,&claims)!=nil||claims.Audience!=embedAudience||claims.Subject==""||len(claims.Subject)>256||!embedPage(claims.Page)||claims.Expires<=now.Unix()||claims.Expires>now.Add(2*time.Minute).Unix(){return claims,invalid}
 nonce,e:=hex.DecodeString(claims.Nonce);if e!=nil||len(nonce)!=16{return claims,invalid}
 return claims,nil
}
func(s *Server) embedSession() (string,error){
 var nonce [16]byte;if _,e:=rand.Read(nonce[:]);e!=nil{return "",e}
 value:=strconv.FormatInt(time.Now().Add(2*time.Hour).Unix(),10)+"."+hex.EncodeToString(nonce[:])
 h:=hmac.New(sha256.New,s.secret[:]);h.Write([]byte("embed-session-v1|"+value))
 return value+"."+base64.RawURLEncoding.EncodeToString(h.Sum(nil)),nil
}
func(s *Server) embeddedAuthenticated(r *http.Request)bool{
 if s.opt.Embed.Secret==""{return false}
 c,e:=r.Cookie(embedCookie);if e!=nil{return false}
 p:=strings.Split(c.Value,".");if len(p)!=3{return false}
 expiry,e:=strconv.ParseInt(p[0],10,64);if e!=nil||expiry<=time.Now().Unix(){return false}
 given,e:=base64.RawURLEncoding.DecodeString(p[2]);if e!=nil{return false}
 h:=hmac.New(sha256.New,s.secret[:]);h.Write([]byte("embed-session-v1|"+p[0]+"."+p[1]))
 return hmac.Equal(given,h.Sum(nil))
}
// Embedded sessions may only use the three read-only analytical workspaces.
// The POST operations create/release query handles, never mutate warehouse,
// settings, backups or globally cancel shared jobs.
func embeddedRouteAllowed(r *http.Request)bool{
 p:=r.URL.Path
 switch r.Method{
 case "GET":
  if p==apiPrefix+"/me"||p==apiPrefix+"/status"||p==apiPrefix+"/filter-options"{return true}
  parts:=strings.Split(strings.TrimPrefix(p,apiPrefix+"/"),"/")
  return strings.HasPrefix(p,apiPrefix+"/")&&((len(parts)==3&&parts[0]=="queries")||(len(parts)==2&&parts[0]=="query-jobs"&&r.URL.Query().Get("waiter_id")!=""))
 case "POST":
  return p==apiPrefix+"/queries"||p==apiPrefix+"/query-jobs"||(strings.HasPrefix(p,apiPrefix+"/query-jobs/")&&strings.HasSuffix(p,"/release"))
 }
 return false
}
func(s *Server) exchangeEmbed(w http.ResponseWriter,r *http.Request){
 if s.opt.Embed.Secret==""{fail(w,404,"EMBED_DISABLED");return}
 if r.Header.Get("X-Analytics-Action")!="1"{fail(w,403,"ACTION_HEADER_REQUIRED");return}
 var b struct{SKey string `json:"skey"`;Page string `json:"page"`}
 if decode(w,r,&b)!=nil{fail(w,400,"INVALID_EMBED_TICKET");return}
 claims,e:=verifyEmbedTicket(b.SKey,s.opt.Embed,time.Now())
 if e!=nil||claims.Page!=b.Page{fail(w,401,"INVALID_EMBED_TICKET");return}
 // Redis failure is fail-closed; replay protection spans process restarts.
 // The nonce is in a distinct namespace, not the query result cache keyspace.
 if s.cache==nil||s.cache.client==nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 ok,e:=s.cache.client.SetNX(r.Context(),s.cache.prefix+"embed-nonce:"+claims.Nonce,"1",3*time.Minute).Result()
 if e!=nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 if !ok{fail(w,401,"EMBED_TICKET_USED");return}
 value,e:=s.embedSession();if e!=nil{fail(w,503,"EMBED_AUTH_UNAVAILABLE");return}
 http.SetCookie(w,&http.Cookie{Name:embedCookie,Value:value,Path:"/",HttpOnly:true,Secure:true,SameSite:http.SameSiteNoneMode,MaxAge:7200})
 s.embedLastAccepted.Store(time.Now().Unix())
 writeJSON(w,200,map[string]string{"role":"embed-readonly","page":claims.Page})
}
