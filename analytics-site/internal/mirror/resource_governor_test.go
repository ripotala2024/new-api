package mirror

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestResourceGovernorGatePriorityAndCanceledWaiter(t *testing.T) {
	g:=newResourceGovernor()
	s:=&Store{gate:make(chan struct{},1),governor:g}
	ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
	defer cancel()
	require.NoError(t,s.acquire(ctx))
	type grant struct{task resourceTask; err error}
	result:=make(chan grant,4)
	queue:=func(work context.Context,task resourceTask){
		go func(){result<-grant{task,s.acquire(withResourceTask(work,task))}}()
		require.Eventually(t,func()bool{return g.view(ResourceSample{}).Waiting[task.label()]==1},time.Second,time.Millisecond)
	}
	queue(ctx,resourceExport)
	queue(ctx,resourceQuery)
	queue(ctx,resourceSync)
	stopped,stop:=context.WithCancel(ctx)
	queue(stopped,resourceWarm)
	stop()
	select{
	case got:=<-result:
		require.Equal(t,resourceWarm,got.task)
		require.ErrorIs(t,got.err,context.Canceled)
	case <-ctx.Done():t.Fatal(ctx.Err())
	}
	require.Zero(t,g.view(ResourceSample{}).Waiting["warm"])
	s.release()
	for _,want:=range []resourceTask{resourceSync,resourceQuery,resourceExport}{
		select{
		case got:=<-result:
			require.NoError(t,got.err)
			require.Equal(t,want,got.task)
			s.release()
		case <-ctx.Done():t.Fatal(ctx.Err())
		}
	}
	require.Empty(t,g.view(ResourceSample{}).Waiting)
	require.True(t,s.tryAcquireIdle())
	s.release()
}

func TestResourceGovernorAgingAndIndependentGates(t *testing.T){
	g:=newResourceGovernor()
	gate:=make(chan struct{},1)
	other:=make(chan struct{},1)
	now:=time.Now()
	exp:=&resourceWaiter{gate:gate,task:resourceExport,at:now.Add(-31*time.Second)}
	query:=&resourceWaiter{gate:gate,task:resourceQuery,at:now.Add(-time.Second)}
	sync:=&resourceWaiter{gate:gate,task:resourceSync,at:now}
	warm:=&resourceWaiter{gate:gate,task:resourceWarm,at:now.Add(-time.Hour)}
	g.waiters=[]*resourceWaiter{warm,exp,query,sync}
	require.Same(t,exp,g.bestLocked(gate,now))
	require.Nil(t,g.bestLocked(other,now))
	require.False(t,g.tryIdle(gate))
	require.True(t,g.tryIdle(other))
	<-other
}

func TestResourceGovernorAggregateLeaseAndPressure(t *testing.T){
	g:=newResourceGovernor()
	ctx:=context.Background()
	sample:=ResourceSample{MemoryMax:"2147483648",MemoryCurrent:"268435456"}
	customer:=EngineBudget{MemoryMB:128,Threads:1,SpillMB:4096}
	_,releaseCustomer,err:=g.lease(ctx,"customer",resourceCustomer,customer,sample,false)
	require.NoError(t,err)
	admin:=EngineBudget{MemoryMB:1000,Threads:2,SpillMB:8192}
	_,_,err=g.lease(ctx,"admin",resourceMaintenance,admin,sample,false)
	require.ErrorIs(t,err,errResourcePressure)
	got,releaseAdmin,err:=g.lease(ctx,"admin",resourceExport,admin,sample,true)
	require.NoError(t,err)
	require.Equal(t,945,got.MemoryMB)
	v:=g.view(sample)
	require.Equal(t,1073,v.CeilingMB)
	require.Equal(t,1073,v.LeasedMB)
	require.Len(t,v.Active,2)
	_,_,err=g.lease(ctx,"admin",resourceQuery,customer,sample,true)
	require.ErrorIs(t,err,errResourcePressure)
	releaseAdmin()
	releaseAdmin()
	// 70% working set plus 1/8 safety reserve and the peer lease leaves 247 MB.
	sample.MemoryCurrent="1503238554"
	got,releaseAdmin,err=g.lease(ctx,"admin",resourceQuery,admin,sample,true)
	require.NoError(t,err)
	require.Equal(t,247,got.MemoryMB)
	releaseAdmin()
	releaseCustomer()
	v=g.view(sample)
	require.Zero(t,v.LeasedMB)
	require.Empty(t,v.Active)
	require.Equal(t,uint64(2),v.Refused)
}

func TestResourceGovernorSmallPodAndCriticalPressure(t *testing.T){
	g:=newResourceGovernor()
	ctx:=context.Background()
	sample:=ResourceSample{MemoryMax:"1073741824",MemoryCurrent:"536870912"}
	b:=EngineBudget{MemoryMB:400,Threads:1,SpillMB:4096}
	_,release,err:=g.lease(ctx,"admin",resourceSync,b,sample,false)
	require.NoError(t,err)
	b.MemoryMB=128
	_,releaseCustomer,err:=g.lease(ctx,"customer",resourceCustomer,b,sample,true)
	require.NoError(t,err)
	require.Equal(t,528,g.view(sample).LeasedMB)
	releaseCustomer()
	release()
	sample.MemoryCurrent="1006632960"
	_,_,err=g.lease(ctx,"admin",resourceQuery,b,sample,true)
	require.ErrorIs(t,err,errResourcePressure)
	require.Zero(t,g.view(sample).LeasedMB)
	canceled,stop:=context.WithCancel(ctx)
	stop()
	_,_,err=g.lease(canceled,"admin",resourceQuery,b,ResourceSample{},true)
	require.ErrorIs(t,err,context.Canceled)
}
