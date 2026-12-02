package mirror

import (
 "context"
 "crypto/rand"
 "encoding/hex"
 "errors"
 "time"
)

const embedSecretKey="ANALYTICS_EMBED_SKEY_SECRET"
const embedOriginKey="ANALYTICS_EMBED_PARENT_ORIGIN"

func embedPairChanged(before,after map[string]string)bool{
 return changedRuntimeKeys(before,after,embedSecretKey,embedOriginKey)
}
func(c *runtimeConfig) validateEmbedEdit(values map[string]string)error{
 before,after:=c.effective(c.state.Current.Values),c.effective(values)
 if !embedPairChanged(before,after){return nil}
 // The two settings are one authorization boundary, even when just one
 // changes or the candidate is a historical rollback.
 if c.locked[embedSecretKey]||c.locked[embedOriginKey]{return errors.New("EMBED_CONFIG_DEPLOYMENT_LOCKED")}
 if len(c.key)!=32{return errors.New("CONFIG_MASTER_KEY_REQUIRED")}
 _,e:=readEmbedConfigFrom(valueGetter(after),after["ANALYTICS_INSECURE_HTTP"]=="1")
 if e!=nil{return errors.New("EMBED_CONFIG_INVALID")}
 return nil
}

type embedConfigStatus struct{
 ActiveEnabled bool `json:"active_enabled"`
 SavedEnabled bool `json:"saved_enabled"`
 ActiveOrigin string `json:"active_origin"`
 SavedOrigin string `json:"saved_origin"`
 Locked bool `json:"locked"`
 ShadowedOverride bool `json:"shadowed_override"`
 Encrypted bool `json:"encrypted"`
 SecureCookies bool `json:"secure_cookies"`
 Pending bool `json:"pending"`
 LastAcceptedAt int64 `json:"last_accepted_at,omitempty"`
}
func(s *Server) embedConfigurationStatus(c *runtimeConfig)embedConfigStatus{
 desired:=c.effective(c.state.Current.Values)
 saved,e:=readEmbedConfigFrom(valueGetter(desired),desired["ANALYTICS_INSECURE_HTTP"]=="1")
 _,secretOverride:=c.state.Current.Values[embedSecretKey]
 _,originOverride:=c.state.Current.Values[embedOriginKey]
 return embedConfigStatus{
  ActiveEnabled:s.opt.Embed.Secret!=""&&s.opt.Embed.ParentOrigin!="",
  SavedEnabled:e==nil&&saved.Secret!="",
  ActiveOrigin:s.opt.Embed.ParentOrigin,SavedOrigin:saved.ParentOrigin,
  Locked:c.locked[embedSecretKey]||c.locked[embedOriginKey],
  ShadowedOverride:(secretOverride&&c.locked[embedSecretKey])||(originOverride&&c.locked[embedOriginKey]),
  Encrypted:len(c.key)==32,SecureCookies:!s.opt.InsecureHTTP,
  Pending:embedPairChanged(c.active,desired),
  LastAcceptedAt:s.embedLastAccepted.Load(),
 }
}

// Use a nonce that cannot be a signed ticket nonce (which must be 32 hex
// characters), and the same Redis namespace and SET NX operation as the
// real exchange. The disposable key expires automatically. No secret,
// user data or outbound HTTP call is involved.
func checkEmbedReplay(ctx context.Context,set func(context.Context,string)(bool,error))error{
 var nonce [16]byte
 if _,e:=rand.Read(nonce[:]);e!=nil{return errors.New("EMBED_AUTH_UNAVAILABLE")}
 key:="probe-"+hex.EncodeToString(nonce[:])
 ok,e:=set(ctx,key)
 if e!=nil||!ok{return errors.New("EMBED_AUTH_UNAVAILABLE")}
 ok,e=set(ctx,key)
 if e!=nil||ok{return errors.New("EMBED_AUTH_UNAVAILABLE")}
 return nil
}
func testEmbedConfig(ctx context.Context,o Options)error{
 if o.Embed.Secret==""{return nil} // disabling must not depend on Redis availability
 c,e:=NewResultCache(ctx,o.RedisURL,o.RedisNamespace)
 if e!=nil{return errors.New("EMBED_AUTH_UNAVAILABLE")}
 defer c.Close()
 return checkEmbedReplay(ctx,func(ctx context.Context,nonce string)(bool,error){
  return c.client.SetNX(ctx,c.prefix+"embed-nonce:"+nonce,"1",30*time.Second).Result()
 })
}
func embedTestScope(o Options)string{
 if o.Embed.Secret==""{return "embed-disabled"}
 return "embed-local-replay"
}
