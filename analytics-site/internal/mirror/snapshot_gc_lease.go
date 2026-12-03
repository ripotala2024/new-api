package mirror

import (
	"math"
	"sync"

	"github.com/QuantumNous/new-api/analytics-site/internal/snapshotgc"
)

// A lease protects a generation floor, not just the current version. A
// handler may select any issued version and can observe later publications.
// A detached worker inherits the captured snapshot's generation before the
// request returns. Keeping the range is deliberately conservative: a very
// long task can retain extra versions but cannot lose its inputs.
type gcLeaseBook struct {
	mu sync.Mutex
	floors map[int64]int
}
func(s *Store) gcKnownFloorLocked() int64 {
	floor:=int64(math.MaxInt64)
	if s.active.Sequence<=0{return 1}
	floor=s.active.Sequence
	for _,m:=range s.versions{if m.Sequence>0&&m.Sequence<floor{floor=m.Sequence}}
	return floor
}

// Registration order is lease mutex -> Store.mu. GC follows the same order;
// publication never takes the lease mutex. A scope must be opened before
// reading Current/Version, or while its parent scope is still held.
func(s *Store) beginGCScope(snapshot string) func(){
	if s==nil{return func(){}}
	b:=&s.gcLeases
	b.mu.Lock()
	s.mu.RLock()
	floor:=s.gcKnownFloorLocked()
	s.mu.RUnlock()
	if snapshot!=""&&snapshot!="latest"{
		if seq,ok:=snapshotgc.Sequence(snapshot);ok{if seq<floor{floor=seq}}else{floor=1}
	}
	if b.floors==nil{b.floors=map[int64]int{}}
	b.floors[floor]++
	b.mu.Unlock()
	var once sync.Once
	return func(){once.Do(func(){b.mu.Lock();if b.floors[floor]<=1{delete(b.floors,floor)}else{b.floors[floor]--};b.mu.Unlock()})}
}
func(s *Store) gcRoots() snapshotgc.Roots{
	s.gcLeases.mu.Lock();defer s.gcLeases.mu.Unlock()
	return s.gcRootsLocked()
}
func(s *Store) gcRootsLocked() snapshotgc.Roots{
	s.mu.RLock();defer s.mu.RUnlock()
	r:=snapshotgc.Roots{Current:s.active.ID,Known:map[string][]snapshotgc.File{},Floor:s.gcKnownFloorLocked()}
	for floor:=range s.gcLeases.floors{if floor<r.Floor{r.Floor=floor}}
	add:=func(m Manifest){
		if m.ID==""{return}
		f:=make([]snapshotgc.File,0,len(m.Files))
		for _,v:=range m.Files{f=append(f,snapshotgc.File{Path:v.Path,SHA256:v.SHA256,Rows:v.Rows})}
		r.Known[m.ID]=f
	}
	for _,m:=range s.versions{add(m)};add(s.active)
	return r
}
