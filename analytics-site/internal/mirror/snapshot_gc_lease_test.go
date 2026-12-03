package mirror

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/snapshot"
)
func gcLeaseFixture(seq int64) Manifest{
	return Manifest{Manifest:snapshot.Manifest{ID:newID(seq)},Sequence:seq}
}
func TestGCGenerationLeaseSurvivesEviction(t *testing.T){
	a:=gcLeaseFixture(1700000000000000001);b:=gcLeaseFixture(a.Sequence+100)
	s:=&Store{active:a,versions:map[string]Manifest{a.ID:a}}
	parent:=s.beginGCScope("")
	s.mu.Lock();s.active=b;s.versions=map[string]Manifest{b.ID:b};s.mu.Unlock()
	child:=s.beginGCScope(a.ID)
	parent()
	if got:=s.gcRoots().Floor;got!=a.Sequence{t.Fatalf("lease lost: %d",got)}
	child();child()
	if got:=s.gcRoots().Floor;got!=b.Sequence{t.Fatalf("lease not released: %d",got)}
}
func TestGCQueryCancellationKeepsLeaseUntilWorkerReturns(t *testing.T){
	a:=gcLeaseFixture(1700000000000000001);b:=gcLeaseFixture(a.Sequence+100)
	s:=&Store{active:a,versions:map[string]Manifest{a.ID:a}}
	j:=NewQueryJobs();j.gcScope=s.beginGCScope
	ctx,cancel:=context.WithCancel(context.Background());defer cancel()
	started,finish:=make(chan struct{}),make(chan struct{})
	closed:=false;defer func(){if !closed{close(finish)}}()
	job,e:=j.Start(ctx,"lease","statistics",a.ID,time.Minute,func(ctx context.Context)(json.RawMessage,error){
		close(started);<-ctx.Done();<-finish;return nil,ctx.Err()
	});if e!=nil{t.Fatal(e)}
	select{case <-started:case <-time.After(3*time.Second):t.Fatal("worker did not start")}
	s.mu.Lock();s.active=b;s.versions=map[string]Manifest{b.ID:b};s.mu.Unlock()
	j.Cancel(job.ID)
	if got:=s.gcRoots().Floor;got!=a.Sequence{t.Fatal("cancel released active reader lease")}
	close(finish);closed=true
	deadline:=time.Now().Add(3*time.Second)
	for time.Now().Before(deadline){
		if s.gcRoots().Floor==b.Sequence{return}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("completed worker did not release snapshot lease")
}
