package mirror

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestTrafficConfig(t *testing.T) {
	values := map[string]string{
		"ANALYTICS_TRAFFIC_ENABLED":"1", "ANALYTICS_TRAFFIC_ORIGIN":"https://new-api.example",
		"ANALYTICS_TRAFFIC_USER_ID":"42", "ANALYTICS_TRAFFIC_ACCESS_TOKEN":"fixture-token",
	}
	get := func(k string)string{return values[k]}
	if c,e:=readTrafficConfig(get,"mirror");e!=nil||!c.enabled||c.userID!=42{t.Fatal("valid config rejected",e)}
	if _,e:=readTrafficConfig(get,"demo");e==nil{t.Fatal("demo accepted production integration")}
	for _,origin:=range []string{"http://new-api.example","https://user:pass@new-api.example","https://new-api.example/api","https://new-api.example/?q=1","https://new-api.example/#a"}{
		values["ANALYTICS_TRAFFIC_ORIGIN"]=origin
		if _,e:=readTrafficConfig(get,"mirror");e==nil{t.Fatal("unsafe origin accepted",origin)}
	}
	values["ANALYTICS_TRAFFIC_ENABLED"]="0"
	if c,e:=readTrafficConfig(get,"mirror");e!=nil||c.enabled{t.Fatal("disabled config should not require credentials")}
}

func TestTrafficCacheAndMissingHours(t *testing.T) {
	now:=time.Unix(1800000123,0)
	hour:=now.Unix()/3600*3600
	var calls atomic.Int32
	var failing atomic.Bool
	up:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		calls.Add(1)
		if r.Method!="GET"||r.URL.Path!="/api/data/"||r.Header.Get("Authorization")!="Bearer fixture-token"||r.Header.Get("New-Api-User")!="42"{
			t.Error("incorrect upstream request");w.WriteHeader(401);return
		}
		if failing.Load(){http.Error(w,"private upstream detail",500);return}
		q:=r.URL.Query()
		if q.Get("start_timestamp")!=strconv.FormatInt(hour-47*3600,10)||q.Get("default_time")!="hour"||q.Get("username")!=""{
			t.Error("incorrect range/filter",q)
		}
		fmt.Fprintf(w,`{"success":true,"data":[{"model_name":"model-a","created_at":%d,"count":12},{"model_name":"model-b","created_at":%d,"count":5},{"model_name":"model-a","created_at":%d,"count":3}]}`,hour-7200,hour-7200,hour)
	}))
	defer up.Close()
	s:=newTrafficService(trafficConfig{enabled:true,origin:up.URL,userID:42,token:"fixture-token"})
	a:=s.read(context.Background(),now)
	if a.Status!="ok"||a.Data==nil||len(a.Data.Buckets)!=48||len(a.Data.Models)!=2{t.Fatalf("unexpected result: %+v",a)}
	if a.Data.Buckets[45].Total!=17||!a.Data.Buckets[45].Reported||a.Data.Buckets[46].Reported||!a.Data.Buckets[47].Partial||a.Data.Buckets[47].Total!=3{t.Fatalf("incorrect bucket semantics: %+v",a.Data.Buckets[45:])}
	if b:=s.read(context.Background(),now.Add(time.Minute));b.Data!=a.Data||calls.Load()!=1{t.Fatal("cache missed")}
	failing.Store(true)
	b:=s.read(context.Background(),now.Add(5*time.Minute))
	if b.Status!="stale"||b.Data!=a.Data||b.Error!=errTrafficUnavailable.Error()||calls.Load()!=2{t.Fatalf("last good data lost: %+v",b)}
	if c:=s.read(context.Background(),now.Add(5*time.Minute+time.Second));c.Status!="stale"||calls.Load()!=2{t.Fatal("retry throttling failed")}
}

func TestTrafficTopModelsAndBounds(t *testing.T) {
	start:=int64(360000)
	rows:=[]trafficRow{}
	for i:=0;i<15;i++{ts,n:=start,int64(i+1);rows=append(rows,trafficRow{Model:fmt.Sprintf("m%02d",i),Timestamp:&ts,Count:&n})}
	out,e:=buildTrafficSnapshot(rows,start+47*3600,start)
	if e!=nil||len(out.Models)!=13||!out.Models[12].Other||out.Models[12].Counts[0]!=6||out.Buckets[0].Total!=120{t.Fatalf("incorrect top models: %+v %v",out,e)}
	n:=int64(-1);rows[0].Count=&n
	if _,e=buildTrafficSnapshot(rows,start+47*3600,start);e==nil{t.Fatal("negative count accepted")}
}

func TestTrafficNoRedirectOrOversize(t *testing.T) {
	var followed atomic.Bool
	dest:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){followed.Store(true)}))
	defer dest.Close()
	for _,kind:=range []string{"redirect","oversize","invalid"}{
		t.Run(kind,func(t *testing.T){
			up:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
				switch kind{
				case "redirect":http.Redirect(w,r,dest.URL,http.StatusFound)
				case "oversize":fmt.Fprint(w,strings.Repeat("x",trafficMaxBody+1))
				default:fmt.Fprint(w,`{"success":true,"data":[{"model_name":"x","count":1}]}`)
				}
			}))
			defer up.Close()
			s:=newTrafficService(trafficConfig{enabled:true,origin:up.URL,userID:42,token:"fixture-token"})
			if r:=s.read(context.Background(),time.Now());r.Status!="unavailable"||r.Data!=nil{t.Fatalf("unsafe response accepted: %+v",r)}
		})
	}
	if followed.Load(){t.Fatal("redirect followed")}
}

func TestTrafficConcurrentRequests(t *testing.T) {
	entered,release:=make(chan struct{}),make(chan struct{})
	var calls atomic.Int32
	up:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		calls.Add(1);close(entered);<-release;fmt.Fprint(w,`{"success":true,"data":[]}`)
	}))
	defer up.Close()
	s:=newTrafficService(trafficConfig{enabled:true,origin:up.URL,userID:42,token:"fixture-token"})
	now:=time.Now()
	done:=make(chan trafficResponse,1)
	go func(){done<-s.read(context.Background(),now)}()
	<-entered
	b:=s.read(context.Background(),now)
	close(release)
	a:=<-done
	if b.Status!="refreshing"||calls.Load()!=1||a.Status!="ok"||a.Data==nil{t.Fatalf("concurrent fetch not coalesced: %+v %+v",a,b)}
}
