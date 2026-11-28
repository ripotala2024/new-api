package mirror
import("crypto/hmac";"crypto/sha256";"encoding/base64";"encoding/json";"net/http/httptest";"strings";"testing";"time")
func TestEmbedTicketAndReadOnlyRoutes(t *testing.T){
 now:=time.Unix(1800000000,0);c:=EmbedConfig{Secret:strings.Repeat("x",40)}
 b,_:=json.Marshal(embedClaims{Audience:embedAudience,Subject:"admin",Page:"rank",Nonce:strings.Repeat("a",32),Expires:now.Add(time.Minute).Unix()})
 body:=base64.RawURLEncoding.EncodeToString(b);h:=hmac.New(sha256.New,[]byte(c.Secret));h.Write([]byte(embedAudience+"|"+body));raw:=body+"."+base64.RawURLEncoding.EncodeToString(h.Sum(nil))
 if v,e:=verifyEmbedTicket(raw,c,now);e!=nil||v.Page!="rank"{t.Fatalf("valid ticket %v %v",v,e)}
 if _,e:=verifyEmbedTicket(raw+"x",c,now);e==nil{t.Fatal("tampering accepted")}
 if _,e:=verifyEmbedTicket(raw,c,now.Add(time.Minute));e==nil{t.Fatal("expired ticket accepted")}
 for _,p:=range []string{"/admin/sync","/admin/backup","/query-jobs/123/cancel","/admin/settings","/logout"}{if embeddedRouteAllowed(httptest.NewRequest("POST",apiPrefix+p,nil)){t.Fatalf("mutation allowed %s",p)}}
 if !embeddedRouteAllowed(httptest.NewRequest("POST",apiPrefix+"/queries",nil)){t.Fatal("read query blocked")}
 s:=&Server{opt:Options{Embed:c}};r:=httptest.NewRequest("GET","/",nil);value,e:=s.embedSession();if e!=nil{t.Fatal(e)}
 r.Header.Set("Cookie","analytics_session="+value);if s.authenticated(r){t.Fatal("embed session accepted as administrator")}
}
