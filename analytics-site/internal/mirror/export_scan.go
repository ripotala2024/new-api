package mirror

import (
	"bufio"
	"container/heap"
	"context"
	"database/sql"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Export has a different workload from a short online read. Keep the normal
// pressure admission and configured budget, but never multiply sort buffers
// by using additional DuckDB threads for an export shard.
type exportReadKey struct{}

const exportMergeFanIn = 16

type exportScanSpec struct {
	start, end int64
	predicate string
	args []any
	bill bool
}

func (s exportScanSpec) order() string {
	if s.bill {
		return "created_at,id,site,source_id"
	}
	return "id DESC,site,source_id"
}

// The partition key is the immutable event identity, NOT a mutable filter
// such as channel or token. Every revision stays in the same shard.
// For logs the range spans the whole requested window, retaining the original
// cross-date deduplication and ID order.
func exportInitialParts(m Manifest, spec exportScanSpec, memoryMB int) int {
	var rows int64
	for _, f := range m.Files {
		k,d,ok := pathKindDay(f.Path)
		if ok && k=="common" && d>=day(spec.start) && d<=day(spec.end-1) {
			rows += f.Rows
		}
	}
	target := int64(65536)
	if memoryMB >= 384 {
		target = 131072
	}
	if memoryMB <= 192 {
		target = 32768
	}
	return segmentCount(rows,target)
}

type exportRun struct {
	path string
	rows, bytes int64
	digest string
}

type exportRunSet struct {
	dir string
	budget *analyticsBillBudget
	held int64
	next int
}

func (s *exportRunSet) write(ctx context.Context, produce func(func(Record) error) error) (run exportRun, err error) {
	s.next++
	return s.writePath(ctx,filepath.Join(s.dir,fmt.Sprintf("run-%06d.gob",s.next)),produce)
}
func (s *exportRunSet) writePath(ctx context.Context,path string,produce func(func(Record)error)error)(run exportRun,err error){
	run.path=path
	if err=checkFree(filepath.Dir(path));err!=nil{return run,err}
	w,err:=newAnalyticsBillBudgetWriter(run.path,s.budget.limit,s.budget)
	if err!=nil{return run,err}
	ok:=false
	defer func(){
		if !ok {
			w.discard()
			_ = os.Remove(run.path)
		}
	}()
	buf:=bufio.NewWriterSize(w,64*1024)
	enc:=gob.NewEncoder(buf)
	err=produce(func(r Record)error{
		if e:=ctx.Err();e!=nil{return e}
		if run.rows%1024==0 {
			if e:=checkFree(filepath.Dir(path));e!=nil{return e}
		}
		// The selected schema consists only of nullable SQL scalar values.
		// gob keeps int64 values exact (unlike a JSON float round trip).
		if e:=enc.Encode(r);e!=nil{return e}
		run.rows++
		return nil
	})
	if err!=nil{return run,err}
	if err=buf.Flush();err!=nil{return run,err}
	run.bytes,run.digest,err=w.finish()
	if err!=nil{return run,err}
	s.held+=run.bytes
	ok=true
	return run,nil
}

func (s *exportRunSet) remove(run exportRun) error {
	if err:=os.Remove(run.path);err!=nil{return err}
	s.held-=run.bytes
	s.budget.release(run.bytes)
	return nil
}

type exportRunCursor struct {
	file *os.File
	decoder *gob.Decoder
	left int64
	record Record
	key pageCursor
}

func (r *exportRunCursor) advance() (bool,error) {
	if r.left==0 {
		var extra Record
		err:=r.decoder.Decode(&extra)
		if err==io.EOF{return false,nil}
		if err==nil{return false,errors.New("export run has excess records")}
		return false,err
	}
	var next Record
	if err:=r.decoder.Decode(&next);err!=nil{return false,fmt.Errorf("incomplete export run: %w",err)}
	r.left--
	r.record=next
	r.key=cursorOf(next)
	return true,nil
}

type exportRunHeap struct {
	items []*exportRunCursor
	bill bool
}

func (h exportRunHeap) Len()int{return len(h.items)}
func (h exportRunHeap) Less(i,j int)bool{
	a,b:=h.items[i].key,h.items[j].key
	if h.bill && a.CreatedAt!=b.CreatedAt{return a.CreatedAt<b.CreatedAt}
	if a.ID!=b.ID {
		if h.bill{return a.ID<b.ID}
		return a.ID>b.ID
	}
	if a.Site!=b.Site{return a.Site<b.Site}
	return a.SourceID<b.SourceID
}
func (h exportRunHeap) Swap(i,j int){h.items[i],h.items[j]=h.items[j],h.items[i]}
func (h *exportRunHeap) Push(v any){h.items=append(h.items,v.(*exportRunCursor))}
func (h *exportRunHeap) Pop()any{
	n:=len(h.items)-1
	v:=h.items[n]
	h.items[n]=nil
	h.items=h.items[:n]
	return v
}

// At most 16 open files and one decoded row per input. The SQL engine is not
// held while merging, so ordinary queries and sync can make progress.
func mergeExportRuns(ctx context.Context,runs []exportRun,bill bool,emit func(Record)error)error{
	h:=&exportRunHeap{bill:bill}
	for _,run:=range runs{
		if err:=ctx.Err();err!=nil{return err}
		f,err:=os.Open(run.path)
		if err!=nil{return err}
		defer f.Close()
		c:=&exportRunCursor{file:f,decoder:gob.NewDecoder(bufio.NewReaderSize(f,64*1024)),left:run.rows}
		ok,err:=c.advance()
		if err!=nil{return err}
		if ok{heap.Push(h,c)}
	}
	for h.Len()>0{
		if err:=ctx.Err();err!=nil{return err}
		c:=heap.Pop(h).(*exportRunCursor)
		if err:=emit(c.record);err!=nil{return err}
		ok,err:=c.advance()
		if err!=nil{return err}
		if ok{heap.Push(h,c)}
	}
	return nil
}

// Keep only complete runs. A failed shard can be discarded and split without
// emitting duplicate CSV rows or mutating bill totals. Non-resource errors
// and caller cancellation are never retried.
func (s *Store) exportOrderedRows(ctx context.Context,m Manifest,spec exportScanSpec,parent string,budget *analyticsBillBudget,emit func(Record)error)error{
	s.exportGateOnce.Do(func(){s.exportGate=make(chan struct{},1)})
	select{
	case <-ctx.Done():return ctx.Err()
	case s.exportGate<-struct{}{}:
	}
	defer func(){<-s.exportGate}()
	if err:=ctx.Err();err!=nil{return err}
	dir,err:=os.MkdirTemp(parent,".export-runs-")
	if err!=nil{return err}
	set:=&exportRunSet{dir:dir,budget:budget}
	var cp *exportCheckpoint
	defer func(){
		_ = os.RemoveAll(dir)
		// Keep completed persistent runs charged until the output is committed.
		held:=set.held
		if cp!=nil{held-=cp.held}
		budget.release(held)
	}()
	b:=s.Budget()
	if s.stableResources(){b.MemoryMB=min(b.MemoryMB,256)}
	parts:=exportInitialParts(m,spec,b.MemoryMB)
	if persistent,ok:=ctx.Value(exportCheckpointKey{}).(string);ok&&persistent!=""{
		cp,err=openExportCheckpoint(ctx,persistent,m,spec,parts,budget)
		if err!=nil{return err}
		set.held=cp.held
	}
	runs:=make([]exportRun,0,parts)
	produce:=func(n,bucket int,path string)(exportRun,error){
		var run exportRun
		var err error
		for attempt:=0;attempt<3;attempt++{
			writeRun:=set.write
			if path!=""{writeRun=func(work context.Context,fn func(func(Record)error)error)(exportRun,error){return set.writePath(work,path,fn)}}
			run,err=writeRun(ctx,func(write func(Record)error)error{
				return s.ReadContext(context.WithValue(ctx,exportReadKey{},true),func(work context.Context,db *sql.DB)error{
					base:=s.projectedRelation(m,"common",spec.start,spec.end,false,n,bucket,listColumns+",detail")
					rows,e:=db.QueryContext(work,"SELECT "+listColumns+",detail FROM "+base+" WHERE "+spec.predicate+" ORDER BY "+spec.order(),spec.args...)
					if e!=nil{return e}
					defer rows.Close()
					cols,e:=rows.Columns()
					if e!=nil{return e}
					vals:=make([]any,len(cols))
					dest:=make([]any,len(cols))
					for i:=range vals{dest[i]=&vals[i]}
					for rows.Next(){
						if e=work.Err();e!=nil{return e}
						if e=rows.Scan(dest...);e!=nil{return e}
						record:=make(Record,len(cols))
						for i,k:=range cols{
							switch v:=vals[i].(type){
							case []byte:record[k]=string(v)
							default:record[k]=v
							}
						}
						if e=write(record);e!=nil{return e}
					}
					return rows.Err()
				})
			})
			if !errors.Is(err,errResourcePressure)||attempt==2{break}
			timer:=time.NewTimer(2*time.Second)
			select{
			case <-ctx.Done():timer.Stop();return run,ctx.Err()
			case <-timer.C:
			}
		}
		return run,err
	}
	if cp!=nil{
		runs,err=cp.scan(ctx,set,produce)
	}else{
		err=compareSegments(ctx,parts,func(n,bucket int)error{
			run,e:=produce(n,bucket,"");if e!=nil{return e}
			if run.rows==0{return set.remove(run)}
			runs=append(runs,run);return nil
		})
	}
	if err!=nil{return err}
	// A dense or skewed window can generate many shards. Merge in bounded
	// passes instead of keeping every input open at the same time.
	for len(runs)>exportMergeFanIn{
		next:=make([]exportRun,0,(len(runs)+exportMergeFanIn-1)/exportMergeFanIn)
		for i:=0;i<len(runs);i+=exportMergeFanIn{
			group:=runs[i:min(i+exportMergeFanIn,len(runs))]
			if len(group)==1{next=append(next,group[0]);continue}
			run,e:=set.write(ctx,func(write func(Record)error)error{
				return mergeExportRuns(ctx,group,spec.bill,write)
			})
			if e!=nil{return e}
			next=append(next,run)
			for _,old:=range group{
				if cp!=nil&&filepath.Dir(old.path)==cp.dir{continue}
				if e=set.remove(old);e!=nil{return e}
			}
		}
		runs=next
	}
	return mergeExportRuns(ctx,runs,spec.bill,emit)
}
