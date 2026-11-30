package mirror
import(
 "context"
 "crypto/sha256"
 "encoding/hex"
 "encoding/json"
 "errors"
 "sync"
 "strings"
 "sync/atomic"
 "time"
 "github.com/go-redis/redis/v8"
 "golang.org/x/sync/singleflight"
)
type ResultCache struct{
 client *redis.Client
 prefix string
 group singleflight.Group
 hits atomic.Int64
 misses atomic.Int64
 failures atomic.Int64
 infoMu sync.Mutex
 info RedisInstanceInfo
 infoAttempt time.Time
 policy atomic.Pointer[runtimeCachePolicy]
}
func NewResultCache(ctx context.Context,url,namespace string)(*ResultCache,error){
 if url==""||namespace==""{return nil,errors.New("Redis URL and isolated cache namespace required")}
 opt,e:=redis.ParseURL(url);if e!=nil{return nil,errors.New("invalid Redis configuration")}
 opt.PoolSize=4;opt.MaxRetries=0;opt.DialTimeout=3*time.Second;opt.ReadTimeout=2*time.Second;opt.WriteTimeout=2*time.Second
 c:=redis.NewClient(opt);if e=c.Ping(ctx).Err();e!=nil{c.Close();return nil,errors.New("required Redis connection failed")}
 h:=sha256.Sum256([]byte(namespace))
 return &ResultCache{client:c,prefix:"analytics:mirror:v1:"+hex.EncodeToString(h[:8])+":"},nil
}
func(c *ResultCache) Close(){_ = c.client.Close()}
func(c *ResultCache) Health(ctx context.Context)bool{return c.client.Ping(ctx).Err()==nil}
func(c *ResultCache) Metrics()map[string]int64{return map[string]int64{"hits":c.hits.Load(),"misses":c.misses.Load(),"failures":c.failures.Load()}}
func(c *ResultCache) key(q Query,shape string)string{
 q.Preset="";if len(q.Filters)==0{q.Filters=nil}
 b,_:=json.Marshal(struct{Q Query;Rule,Scope,Shape string}{q,RuleVersion,"admin-v1",shape});h:=sha256.Sum256(b);return c.prefix+hex.EncodeToString(h[:])
}

func(c *ResultCache) Policy()runtimeCachePolicy{
 if c!=nil{if p:=c.policy.Load();p!=nil{return *p}}
 return defaultRuntimeCachePolicy()
}
func(c *ResultCache) setPolicy(p runtimeCachePolicy){c.policy.Store(&p)}
func(c *ResultCache) resultTTL(q Query,shape string)time.Duration{
 p:=c.Policy()
 if strings.HasPrefix(q.SnapshotID,"admin-window-v3-")&&shape!="statistics-recent"&&q.End<=todayStart(time.Now()){return time.Duration(p.HistoryTTL)*time.Second}
 return time.Duration(p.RollingTTL)*time.Second
}

// getCached performs only the Redis lookup portion of getDirect.  It is used
// by the HTTP query-job admission path so a result that has already been
// warmed can be returned without creating a QueryJobs entry or waiting for
// the single DuckDB execution slot.  Redis failures are reported to the
// caller, which may safely fall back to the normal cold-query path.
func(c *ResultCache) getCached(ctx context.Context,q Query,shape string)([]byte,bool,error){
 b,e:=c.client.Get(ctx,c.key(q,shape)).Bytes()
 if e==nil{
  if !json.Valid(b){return nil,false,nil}
  // Legacy cache entries contain Go's original integer digits. Normalize
  // before sending them to JavaScript; no invalidation or recompute needed.
  b,e=rankWireJSON(shape,b)
  if e!=nil||len(b)>maxCacheResultBytes{return nil,false,nil}
  c.hits.Add(1)
  return b,true,nil
 }
 if errors.Is(e,redis.Nil){return nil,false,nil}
 c.failures.Add(1)
 return nil,false,e
}

// Background jobs own their cancellation and longer execution budget. They
// are deduplicated by QueryJobs; unlike the legacy HTTP singleflight path,
// there is no detached 25-second context or surviving computation on cancel.
func(c *ResultCache) getDirect(ctx context.Context,q Query,shape string,fn func(context.Context)(any,error))([]byte,error){
 key:=c.key(q,shape)
 if b,ok,_:=c.getCached(ctx,q,shape);ok{return b,nil}
 if e:=ctx.Err();e!=nil{return nil,e}
 c.misses.Add(1)
 v,e:=fn(ctx);if e!=nil{return nil,e}
 if e=ctx.Err();e!=nil{return nil,e}
 b,e:=marshalCacheResult(shape,v);if e!=nil{return nil,e}
 if e=c.client.Set(ctx,key,b,c.resultTTL(q,shape)).Err();e!=nil{c.failures.Add(1)}
 return b,nil
}
func(c *ResultCache) Get(ctx context.Context,q Query,shape string,fn func(context.Context)(any,error))([]byte,error){
 key:=c.key(q,shape)
 if b,ok,_:=c.getCached(ctx,q,shape);ok{return b,nil}
 c.misses.Add(1)
 // Owner uses a bounded independent context; cancellation of one waiter
 // cannot abort the same query requested by another waiter.
 result:=c.group.DoChan(key,func()(any,error){
  job,cancel:=context.WithTimeout(context.Background(),25*time.Second);defer cancel()
  if b,ok,_:=c.getCached(job,q,shape);ok{return b,nil}
  v,e:=fn(job);if e!=nil{return nil,e}
  b,e:=marshalCacheResult(shape,v);if e!=nil{return nil,e}
  if e=c.client.Set(job,key,b,c.resultTTL(q,shape)).Err();e!=nil{c.failures.Add(1)}
  return b,nil
 })
 select{case <-ctx.Done():return nil,ctx.Err();case r:=<-result:if r.Err!=nil{return nil,r.Err};return r.Val.([]byte),nil}
}

var errWarmCacheWrite=errors.New("warm Redis write failed")
func(c *ResultCache) fillWarm(ctx context.Context,q Query,shape string,fn func(context.Context)(any,error))error{
 if _,ok,e:=c.getCached(ctx,q,shape);e!=nil{return errWarmCacheWrite}else if ok{return nil}
 if e:=ctx.Err();e!=nil{return e}
 v,e:=fn(ctx);if e!=nil{return e}
 if e=ctx.Err();e!=nil{return e}
 b,e:=marshalCacheResult(shape,v);if e!=nil{return e}
 if e=c.client.Set(ctx,c.key(q,shape),b,c.resultTTL(q,shape)).Err();e!=nil{c.failures.Add(1);return errWarmCacheWrite}
 return nil
}
