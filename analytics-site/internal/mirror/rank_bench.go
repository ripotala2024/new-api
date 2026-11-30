package mirror

import(
 "context"
 "encoding/json"
 "errors"
 "flag"
 "fmt"
 "io"
 "math"
 "os"
 "path/filepath"
 "reflect"
 "strconv"
 "strings"
 "time"
)

// Called under the exclusive service writer lock only. Never delete a
// manifest file or a caller-provided directory.
func cleanupRankScratch(root string)error{
 dir:=filepath.Join(root,"rank-work")
 info,e:=os.Lstat(dir);if errors.Is(e,os.ErrNotExist){return nil};if e!=nil{return e}
 if !info.IsDir()||info.Mode()&os.ModeSymlink!=0{return errors.New("invalid rank scratch root")}
 entries,e:=os.ReadDir(dir);if e!=nil{return e}
 for _,entry:=range entries{
  if entry.IsDir()&&strings.HasPrefix(entry.Name(),"query-"){
   if e=os.RemoveAll(filepath.Join(dir,entry.Name()));e!=nil{return e}
  }
 }
 return nil
}

func rankPageEqual(a,b RankPage)bool{
 if a.Total!=b.Total||len(a.Items)!=len(b.Items){return false}
 for i,row:=range a.Items{
  other:=b.Items[i]
  if len(row)!=len(other){return false}
  for k,v:=range row{
   w,ok:=other[k];if !ok{return false}
   if k=="original_quota"||k=="avg_use_time"||k=="error_rate"{
    x,y:=floatValue(v),floatValue(w)
    if math.Abs(x-y)>1e-8*math.Max(1,math.Abs(y)){return false}
   }else if !reflect.DeepEqual(v,w){return false}
  }
 }
 return true
}
func rankBundlesEqual(a,b map[string]RankPage)bool{
 if len(a)!=len(b){return false}
 for k,v:=range a{w,ok:=b[k];if !ok||!rankPageEqual(v,w){return false}}
 return true
}
type rankBenchSample struct{
 PeakScratchBytes int64 `json:"sampled_peak_work_bytes"`
 PeakMemoryBytes int64 `json:"sampled_peak_cgroup_memory_bytes"`
}
type rankBenchResult struct{
 Algorithm string `json:"algorithm"`
 Operation string `json:"operation"`
 OK bool `json:"ok"`
 Error string `json:"error,omitempty"`
 Phase string `json:"phase,omitempty"`
 ElapsedMS int64 `json:"elapsed_ms"`
 Before ResourceSample `json:"before"`
 After ResourceSample `json:"after"`
 Sample rankBenchSample `json:"sample"`
 Rank *RankWorkMetrics `json:"rank,omitempty"`
 ResultRows map[string]int64 `json:"result_group_counts,omitempty"`
 LogCount *int64 `json:"log_count,omitempty"`
}
func benchWorkBytes(root string)int64{
 var n int64
 _=filepath.WalkDir(root,func(_ string,d os.DirEntry,e error)error{
  if e==nil&&!d.IsDir(){if v,e:=d.Info();e==nil&&v.Mode().IsRegular(){n+=v.Size()}}
  return nil
 })
 return n
}
func sampleRankBench(root string,stop <-chan struct{},out chan<- rankBenchSample){
 peak:=rankBenchSample{}
 sample:=func(){
  if n:=benchWorkBytes(root);n>peak.PeakScratchBytes{peak.PeakScratchBytes=n}
  if n,e:=strconv.ParseInt(resourceSample().MemoryCurrent,10,64);e==nil&&n>peak.PeakMemoryBytes{peak.PeakMemoryBytes=n}
 }
 ticker:=time.NewTicker(500*time.Millisecond);defer ticker.Stop();sample()
 for{select{case <-stop:sample();out<-peak;return;case <-ticker.C:sample()}}
}
func disjointBenchRoots(data,work string)bool{
 contained:=func(a,b string)bool{rel,e:=filepath.Rel(a,b);return e==nil&&(rel=="."||(rel!=".."&&!strings.HasPrefix(rel,".."+string(filepath.Separator))))}
 return !contained(data,work)&&!contained(work,data)
}

// No PG, no Redis, no writes to the source. Mount a fixed snapshot read-only
// and provide a separate, writable scratch directory. Each algorithm starts
// with a new DuckDB connection; OS page cache is not forcibly flushed.
func RankBenchCLI(parent context.Context,args []string,out io.Writer)error{
 fs:=flag.NewFlagSet("rank-bench",flag.ContinueOnError)
 data:=fs.String("data-dir","","fixed snapshot root (read-only mount recommended)")
 scratch:=fs.String("scratch-dir","","separate writable work directory")
 snapshotID:=fs.String("snapshot","latest","snapshot ID or latest")
 previousID:=fs.String("previous-snapshot","","compare old/new same-day snapshots in one process, with exact reference checks")
 preset:=fs.String("preset","30d","today|yesterday|7d|30d|60d|custom")
 from:=fs.Int64("start",0,"custom start Unix seconds")
 to:=fs.Int64("end-exclusive",0,"custom exclusive end Unix seconds")
 memory:=fs.Int("memory-mb",512,"DuckDB memory MB")
 spill:=fs.Int("spill-mb",4096,"total temporary work budget MB")
 threads:=fs.Int("threads",1,"DuckDB threads")
 forced:=fs.Int("buckets",0,"0=automatic; power of two for bucket experiment")
 algorithm:=fs.String("algorithm","compare","compare|reference|bucket")
 operation:=fs.String("operation","rankings","rankings|logs|both")
 timeout:=fs.Duration("timeout",5*time.Minute,"maximum per operation")
 limit:=fs.Int("limit",50,"rows per first page (1..200)")
 if e:=fs.Parse(args);e!=nil{return e}
 if fs.NArg()!=0||*data==""||*scratch==""||*limit<1||*limit>200||*timeout<=0||*timeout>time.Hour{return errors.New("invalid benchmark arguments")}
 if *algorithm!="compare"&&*algorithm!="reference"&&*algorithm!="bucket"{return errors.New("invalid benchmark algorithm")}
 if *operation!="rankings"&&*operation!="logs"&&*operation!="both"{return errors.New("invalid benchmark operation")}
 dataPath,e:=filepath.EvalSymlinks(*data);if e!=nil{return e};dataPath,e=filepath.Abs(dataPath);if e!=nil{return e}
 scratchPath,e:=filepath.Abs(*scratch);if e!=nil{return e}
 // Do not create anything in the source tree, including through a symlink.
 if !disjointBenchRoots(dataPath,scratchPath){return errors.New("data and scratch directories must be disjoint")}
 info,e:=os.Stat(scratchPath);if e!=nil||!info.IsDir(){return errors.New("create the separate scratch directory first")}
 scratchPath,e=filepath.EvalSymlinks(scratchPath);if e!=nil||!disjointBenchRoots(dataPath,scratchPath){return errors.New("data and scratch directories must be disjoint")}
 budget:=EngineBudget{MemoryMB:*memory,Threads:*threads,SpillMB:*spill}
 if e=validateEngineBudget(budget,resourceSample());e!=nil{return e}
 loadStart:=time.Now()
 s,e:=NewStore(dataPath,*memory,0);if e!=nil{return e}
 m,e:=s.Version(*snapshotID);if e!=nil{return e};if m.ID==""{return errors.New("no snapshot")}
 loadMS:=time.Since(loadStart).Milliseconds()
 s.setBudget(budget)
 q:=Query{Category:"common",Preset:*preset,Start:*from,End:*to}
 if *preset=="60d"{q.Preset="custom";q.Start=todayStart(time.Unix(m.DataAsOf,0))-59*86400;q.End=m.DataAsOf}
 q,e=Resolve(m,q);if e!=nil{return e}
 if q.Start<m.CoverageStart{q.Start=m.CoverageStart};if q.End>m.DataAsOf{q.End=m.DataAsOf}
 if q.Start>=q.End{return errors.New("benchmark window outside snapshot coverage")}
 if *previousID!=""{
  if *algorithm!="compare"{return errors.New("incremental benchmark requires compare algorithm")}
  previous,e:=s.Version(*previousID);if e!=nil{return e}
  return runIncrementalBench(parent,s,previous,m,q,scratchPath,budget,*forced,*limit,*timeout,out)
 }
 reports:=[]rankBenchResult{}
 run:=func(algo,op string,work func(context.Context,*rankBenchResult)error)error{
  dir,e:=os.MkdirTemp(scratchPath,"analytics-rank-bench-");if e!=nil{return e};defer os.RemoveAll(dir)
  s.WorkRoot=dir
  ctx,cancel:=context.WithTimeout(parent,*timeout);defer cancel()
  r:=rankBenchResult{Algorithm:algo,Operation:op,Before:resourceSample()}
  ctx=context.WithValue(ctx,phaseKey{},phaseReporter(func(phase string,_,_ int){r.Phase=phase}))
  stop:=make(chan struct{});samples:=make(chan rankBenchSample,1);go sampleRankBench(dir,stop,samples)
  started:=time.Now()
  err:=work(ctx,&r)
  r.ElapsedMS=time.Since(started).Milliseconds()
  close(stop);r.Sample=<-samples;r.After=resourceSample()
  if op=="rankings"&&algo=="bucket"{r.Rank=s.EngineStatus(m).LastRank}
  if err!=nil{r.Error=queryError(err)}else{r.OK=true}
  reports=append(reports,r)
  return err
 }
 var oldRank,newRank map[string]RankPage
 var oldLog,newLog LogPage
 var newCount int64
 var rankEqual,logEqual *bool
 optimizedOK:=true
 if *operation=="rankings"||*operation=="both"{
  var oldErr,newErr error
  if *algorithm!="bucket"{oldErr=run("reference","rankings",func(ctx context.Context,r *rankBenchResult)error{
   var e error;oldRank,e=s.referenceRankBundle(ctx,m,q,*limit)
   if e==nil{r.ResultRows=map[string]int64{};for k,p:=range oldRank{r.ResultRows[k]=p.Total}}
   return e
  })}
  if *algorithm!="reference"{newErr=run("bucket","rankings",func(ctx context.Context,r *rankBenchResult)error{
   var e error;newRank,e=s.rankBundleBuckets(ctx,m,q,*limit,*forced)
   if e==nil{r.ResultRows=map[string]int64{};for k,p:=range newRank{r.ResultRows[k]=p.Total}}
   return e
  });optimizedOK=optimizedOK&&newErr==nil}
  if *algorithm=="reference"{optimizedOK=optimizedOK&&oldErr==nil}
  if *algorithm=="compare"&&oldErr==nil&&newErr==nil{v:=rankBundlesEqual(oldRank,newRank);rankEqual=&v;optimizedOK=optimizedOK&&v}
 }
 if *operation=="logs"||*operation=="both"{
  var oldErr,newErr,countErr error
  if *algorithm!="bucket"{oldErr=run("reference","logs",func(ctx context.Context,r *rankBenchResult)error{
   var e error;oldLog,e=s.referenceList(ctx,m,q,*limit,"");if e==nil{n:=oldLog.Total;r.LogCount=&n};return e
  })}
  if *algorithm!="reference"{
   newErr=run("bucket","logs-first-page",func(ctx context.Context,r *rankBenchResult)error{
    var e error;newLog,e=s.ListWithoutTotal(ctx,m,q,*limit,"");if e==nil{r.ResultRows=map[string]int64{"page":int64(len(newLog.Items))}};return e
   })
   countErr=run("bucket","logs-count",func(ctx context.Context,r *rankBenchResult)error{
    var e error;newCount,e=s.CountLogs(ctx,m,q);if e==nil{n:=newCount;r.LogCount=&n};return e
   })
   optimizedOK=optimizedOK&&newErr==nil&&countErr==nil
  }
  if *algorithm=="reference"{optimizedOK=optimizedOK&&oldErr==nil}
  if *algorithm=="compare"&&oldErr==nil&&newErr==nil&&countErr==nil{v:=reflect.DeepEqual(oldLog.Items,newLog.Items)&&oldLog.NextCursor==newLog.NextCursor&&oldLog.Total==newCount;logEqual=&v;optimizedOK=optimizedOK&&v}
 }
 report:=map[string]any{"snapshot_id":m.ID,"start":q.Start,"end_exclusive":q.End,"budget":budget,"snapshot_load_ms":loadMS,"limit":*limit,"runs":reports,"ranking_first_page_parity":rankEqual,"log_first_page_and_count_parity":logEqual,"optimized_ok":optimizedOK,"notes":"Samples are not hard peaks. Reference first, then optimized; no OS cache flush. No source row contents included."}
 enc:=json.NewEncoder(out);enc.SetIndent("","  ");if e=enc.Encode(report);e!=nil{return e}
 if !optimizedOK{return fmt.Errorf("benchmark failed; inspect the JSON report")}
 return nil
}
