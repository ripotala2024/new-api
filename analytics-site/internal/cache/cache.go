// Package cache implements a bounded Redis smoke; production Bundle cache is P3.
package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"
	"github.com/go-redis/redis/v8"
)

// Smoke is explicit and only for an isolated test Redis. It never flushes keys
// or accesses an existing analytics namespace. A random key has a short TTL.
func Smoke(ctx context.Context,url string)error{
	if url==""{return errors.New("ANALYTICS_TEST_REDIS_URL is required")}
	opts,err:=redis.ParseURL(url);if err!=nil{return errors.New("invalid test Redis URL")}
	opts.PoolSize=1;opts.MaxRetries=0;opts.DialTimeout=3*time.Second;opts.ReadTimeout=3*time.Second;opts.WriteTimeout=3*time.Second
	c:=redis.NewClient(opts);defer c.Close()
	if err=c.Ping(ctx).Err();err!=nil{return errors.New("test Redis ping failed")}
	var b [16]byte;if _,err=rand.Read(b[:]);err!=nil{return err}
	key:="analytics:p1-smoke:"+hex.EncodeToString(b[:])
	ok,err:=c.SetNX(ctx,key,"snapshot-fixture",30*time.Second).Result();if err!=nil||!ok{return errors.New("test Redis set failed")}
	defer func(){cleanup,cancel:=context.WithTimeout(context.Background(),time.Second);defer cancel();_ = c.Del(cleanup,key).Err()}()
	value,err:=c.Get(ctx,key).Result();if err!=nil||value!="snapshot-fixture"{return errors.New("test Redis round-trip mismatch")}
	return nil
}
