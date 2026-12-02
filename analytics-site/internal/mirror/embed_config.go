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
func retiredEmbedKey(key string)bool{return key==embedSecretKey||key==embedOriginKey}

// Keep the obsolete field definitions only to load existing encrypted
// revisions and old lock lists; both environment and Portal values are inert.
func ignoreRetiredEmbed(values map[string]string){
 delete(values,embedSecretKey);delete(values,embedOriginKey)
}
type embedConfigStatus struct{
 Available bool `json:"available"`
 SecureCookies bool `json:"secure_cookies"`
 Authentication string `json:"authentication"`
 LastAcceptedAt int64 `json:"last_accepted_at,omitempty"`
}
func(s *Server) embedConfigurationStatus(_ *runtimeConfig)embedConfigStatus{
 return embedConfigStatus{Available:s.embedAvailable(),SecureCookies:!s.opt.InsecureHTTP,Authentication:"source-admin-sk",LastAcceptedAt:s.embedLastAccepted.Load()}
}
func checkEmbedReplay(ctx context.Context,set func(context.Context,string)(bool,error))error{
 var nonce [16]byte;if _,e:=rand.Read(nonce[:]);e!=nil{return errors.New("EMBED_AUTH_UNAVAILABLE")}
 key:="probe-"+hex.EncodeToString(nonce[:])
 ok,e:=set(ctx,key);if e!=nil||!ok{return errors.New("EMBED_AUTH_UNAVAILABLE")}
 ok,e=set(ctx,key);if e!=nil||ok{return errors.New("EMBED_AUTH_UNAVAILABLE")}
 return nil
}
func testEmbedConfig(ctx context.Context,o Options)error{
 if o.Mode!="mirror"||o.InsecureHTTP{return errors.New("EMBED_SECURE_MIRROR_REQUIRED")}
 // Exercise the fixed source schema and SELECT authorization without
 // reading any real user credential. The impossible ID cannot authorize.
 ok,e:=o.Source.embedAdmin(ctx,-1,"")
 if e!=nil||ok{return errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")}
 c,e:=NewResultCache(ctx,o.RedisURL,o.RedisNamespace);if e!=nil{return errors.New("EMBED_AUTH_UNAVAILABLE")};defer c.Close()
 return checkEmbedReplay(ctx,func(ctx context.Context,nonce string)(bool,error){return c.client.SetNX(ctx,c.prefix+"embed-nonce-v2:"+nonce,"1",30*time.Second).Result()})
}
func embedTestScope(_ Options)string{return "embed-source-replay"}
