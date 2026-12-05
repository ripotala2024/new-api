package mirror

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestTrafficCacheAndMissingHours(t *testing.T) {
	now:=time.Unix(1800000123,0)
	hour:=now.Unix()/3600*3600
	var calls atomic.Int32
	var failing atomic.Bool
	s:=&trafficService{fetch:func(_ context.Context,now time.Time)(*trafficSnapshot,error){
		calls.Add(1)
		if failing.Load(){return nil,errTrafficUnavailable}
		return buildTrafficSnapshot([]trafficRow{
			{Model:"model-a",Timestamp:hour-7200,Count:12},
			{Model:"model-b",Timestamp:hour-7200,Count:5},
			{Model:"model-a",Timestamp:hour,Count:3},
		},now.Unix(),hour-47*3600)
	}}
	a:=s.read(context.Background(),now)
	if a.Status!="ok"||a.Data==nil||len(a.Data.Buckets)!=48||len(a.Data.Models)!=2{t.Fatalf("unexpected result: %+v",a)}
	if a.Data.Buckets[45].Total!=17||!a.Data.Buckets[45].Reported||a.Data.Buckets[46].Reported||!a.Data.Buckets[47].Partial||a.Data.Buckets[47].Total!=3{t.Fatalf("incorrect bucket semantics: %+v",a.Data.Buckets[45:])}
	if b:=s.read(context.Background(),now.Add(time.Minute));b.Data!=a.Data||calls.Load()!=1{t.Fatal("cache missed")}
	if b:=s.maintenance();b.Status!="stale"||b.Data!=a.Data||b.Error!=errTrafficMaintenance.Error(){t.Fatal("maintenance must label cached data stale")}
	failing.Store(true)
	b:=s.read(context.Background(),now.Add(5*time.Minute))
	if b.Status!="stale"||b.Data!=a.Data||b.Error!=errTrafficUnavailable.Error()||calls.Load()!=2{t.Fatalf("last good data lost: %+v",b)}
	if c:=s.read(context.Background(),now.Add(5*time.Minute+time.Second));c.Status!="stale"||calls.Load()!=2{t.Fatal("retry throttling failed")}
}

func TestTrafficTopModelsAndBounds(t *testing.T) {
	start:=int64(360000)
	rows:=[]trafficRow{}
	for i:=0;i<15;i++{rows=append(rows,trafficRow{Model:fmt.Sprintf("m%02d",i),Timestamp:start,Count:int64(i+1)})}
	out,e:=buildTrafficSnapshot(rows,start+47*3600,start)
	if e!=nil||len(out.Models)!=13||!out.Models[12].Other||out.Models[12].Counts[0]!=6||out.Buckets[0].Total!=120{t.Fatalf("incorrect top models: %+v %v",out,e)}
	rows[0].Count=-1
	if _,e=buildTrafficSnapshot(rows,start+47*3600,start);e==nil{t.Fatal("negative count accepted")}
}

func TestTrafficSourceErrorRedaction(t *testing.T) {
	for _,test:=range []struct{code string;want error}{{"42501",errTrafficPermission},{"42P01",errTrafficSchema},{"42703",errTrafficSchema},{"57014",errTrafficUnavailable}}{
		if got:=trafficSourceError(&pgconn.PgError{Code:test.code,Message:"private source details"});!errors.Is(got,test.want){t.Fatalf("unexpected error for %s: %v",test.code,got)}
	}
	var disabled *trafficService
	if r:=disabled.read(context.Background(),time.Now());r.Status!="disabled"{t.Fatal("demo mode must be disabled")}
}

func TestTrafficConcurrentRequests(t *testing.T) {
	entered,release:=make(chan struct{}),make(chan struct{})
	var calls atomic.Int32
	s:=&trafficService{fetch:func(_ context.Context,now time.Time)(*trafficSnapshot,error){
		calls.Add(1);close(entered);<-release
		return buildTrafficSnapshot(nil,now.Unix(),now.Unix()/3600*3600-47*3600)
	}}
	now:=time.Now()
	done:=make(chan trafficResponse,1)
	go func(){done<-s.read(context.Background(),now)}()
	<-entered
	b:=s.read(context.Background(),now)
	close(release)
	a:=<-done
	if b.Status!="refreshing"||calls.Load()!=1||a.Status!="ok"||a.Data==nil{t.Fatalf("concurrent fetch not coalesced: %+v %+v",a,b)}
}
