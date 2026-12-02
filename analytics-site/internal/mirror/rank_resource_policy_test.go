package mirror

import (
 "context"
 "errors"
 "testing"
)
func TestRankingBudgetBoundedHeadroom(t *testing.T){
 b:=EngineBudget{MemoryMB:400,Threads:1,SpillMB:4096}
 for _,tc:=range []struct{current string;warm bool;want int;blocked bool}{
  {"200000000",false,320,false},{"350000000",false,288,false},
  {"450000000",false,256,false},{"700000000",false,192,false},
  {"800000000",false,400,true},{"200000000",true,256,false},
 }{
  got,e:=rankingReadBudget(b,boostSample(tc.current,"100000000"),tc.warm)
  if (e!=nil)!=tc.blocked||got.MemoryMB!=tc.want{t.Fatalf("case %+v budget %+v err %v",tc,got,e)}
 }
 b.MemoryMB=220
 got,e:=rankingReadBudget(b,boostSample("200000000","100000000"),false)
 if e!=nil||got.MemoryMB!=220{t.Fatal("configured ceiling exceeded",got,e)}
 b.MemoryMB=400
 got,e=rankingReadBudget(b,ResourceSample{MemoryMax:"max"},false)
 if e!=nil||got.MemoryMB!=256{t.Fatal("unknown telemetry boosted",got,e)}
}

func TestRankingFallbackOnlyReturnsCompleteBundle(t *testing.T){
 oom:=errors.New("Out of Memory Error: failed to pin block")
 calls:=0
 result,e:=rankBundleFallback(context.Background(),true,func(_ context.Context,dims []string,serial bool)(map[string]RankPage,error){
  calls++
  if !serial{return map[string]RankPage{"user":{}},oom}
  if len(dims)!=1{t.Fatal("fallback retained multiple dimensions")}
  return map[string]RankPage{dims[0]:{Total:int64(calls)}},nil
 })
 if e!=nil||calls!=1+len(dimensions)||len(result)!=len(dimensions){t.Fatal("fallback did not complete all dimensions",calls,e,result)}
 calls=0
 result,e=rankBundleFallback(context.Background(),true,func(_ context.Context,dims []string,serial bool)(map[string]RankPage,error){
  calls++
  if !serial{return nil,oom}
  if calls==3{return nil,errResourcePressure}
  return map[string]RankPage{dims[0]:{}},nil
 })
 if e!=errResourcePressure||result!=nil{t.Fatal("partial bundle leaked",result,e)}
 for _,tc:=range []struct{ctx context.Context;e error}{
  {context.Background(),errRankScratch},{context.Background(),errResourcePressure},
  {context.WithValue(context.Background(),rankWarmKey{},true),oom},
 }{
  calls=0
  result,e=rankBundleFallback(tc.ctx,true,func(_ context.Context,_ []string,_ bool)(map[string]RankPage,error){calls++;return nil,tc.e})
  if calls!=1||e!=tc.e||result!=nil{t.Fatal("unexpected retry",calls,e)}
 }
}
