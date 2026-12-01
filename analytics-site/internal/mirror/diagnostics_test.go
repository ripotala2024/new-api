package mirror

import (
 "context"
 "database/sql"
 "errors"
 "strings"
 "testing"
 "time"
)

func TestRedisInfoAllowlistAndMissingFields(t *testing.T){
 raw:="# Server\r\nredis_version:7.4.0\r\nconfig_file:/private/redis.conf\r\n# Memory\r\nused_memory:100\r\nused_memory_peak:200\r\nmaxmemory:0\r\nmaxmemory_policy:allkeys-lru\r\n# Stats\r\nkeyspace_hits:3\r\nkeyspace_misses:0\r\nevicted_keys:-1\r\n# Keyspace\r\ndb2:keys=5,expires=4,avg_ttl=10\r\n"
 d:=parseRedisInfo(raw,2)
 if !d.InfoOK||d.Version!="7.4.0"||d.EvictionPolicy!="allkeys-lru"||d.UsedMemory==nil||*d.UsedMemory!=100||d.MaxMemory==nil||*d.MaxMemory!=0||d.DBKeys==nil||*d.DBKeys!=5||d.DBExpires==nil||*d.DBExpires!=4||d.RSS!=nil||d.EvictedKeys!=nil{t.Fatalf("%+v",d)}
 empty:=parseRedisInfo(raw,1);if empty.DBKeys==nil||*empty.DBKeys!=0{t.Fatal("empty DB must be zero when keyspace section is available")}
 limited:=parseRedisInfo("# Server\nredis_version:7.0.0",0);if limited.DBKeys!=nil||limited.UsedMemory!=nil{t.Fatal("missing fields must stay unknown")}
 if boundedRedisLabel("abc\nsecret")!=""||boundedRedisLabel(strings.Repeat("x",100))!=""{t.Fatal("unsafe label")}
}
func TestEngineMetricsSamplingAndJobCounts(t *testing.T){
 ctx,cancel:=context.WithTimeout(context.Background(),30*time.Second);defer cancel()
 s,e:=NewStore(t.TempDir(),400,1700000000);if e!=nil{t.Fatal(e)}
 e=s.Read(ctx,func(db *sql.DB)error{
  during:=s.EngineStatus(s.Current())
  if !during.Busy||during.ActiveJob!="read"{t.Fatalf("%+v",during)}
  _,e:=db.ExecContext(ctx,"CREATE TEMP TABLE diag_fixture AS SELECT * FROM range(100)")
  return e
 });if e!=nil{t.Fatal(e)}
 d:=s.EngineStatus(s.Current())
 if d.Busy||d.ReadJobs!=1||d.FailedJobs!=0||d.Version==""||d.MemoryBytes==nil||d.SpillBytes==nil||d.SampledAt==0||d.ObservedPeakBytes==nil||d.LastJob!="read"{t.Fatalf("%+v",d)}
 want:=errors.New("synthetic failure")
 if e=s.Read(ctx,func(*sql.DB)error{return want});!errors.Is(e,want){t.Fatal(e)}
 d=s.EngineStatus(s.Current());if d.ReadJobs!=2||d.FailedJobs!=1||d.LastJobOK{t.Fatalf("%+v",d)}
 m,e:=s.Apply(ctx,nil,map[string]Progress{},1700000010,nil);if e!=nil{t.Fatal(e)}
 d=s.EngineStatus(m);if d.WriteJobs!=1||d.LastJob!="write"||!d.LastJobOK||d.FactFiles!=1||d.FactPhysicalRows!=0||d.RankStateFiles!=0{t.Fatalf("%+v",d)}
}
