package mirror

import (
 "context"
 "database/sql"
 "database/sql/driver"
 "errors"
 "fmt"
 "math"
 "sort"
 "time"

 "github.com/duckdb/duckdb-go/v2"
)

// Both historical import and quick catch-up use the Appender. Incoming is a connection-local
// temporary table, and a failed append never publishes a Parquet candidate
// or advances CURRENT. Preserve database/sql's nullable scalar conversion.
func appendHistoricalRows(ctx context.Context,db *sql.DB,rows []Row,seq int64)error{
 conn,e:=db.Conn(ctx);if e!=nil{return e};defer conn.Close()
 return conn.Raw(func(raw any)(err error){
  dc,ok:=raw.(driver.Conn);if !ok{return errors.New("DuckDB native connection unavailable")}
  app,e:=duckdb.NewAppender(dc,"temp","main","incoming");if e!=nil{return fmt.Errorf("open historical appender: %w",e)}
  defer func(){if e:=app.Close();err==nil&&e!=nil{err=fmt.Errorf("flush historical appender: %w",e)}}()
  var values [38]driver.Value
  for _,r:=range rows{
   if e:=ctx.Err();e!=nil{return e}
   // Native numeric vector setters cast directly. Match SQL INTEGER's
   // range check rather than allowing a narrowing conversion to wrap.
   if int64(r.Type)<math.MinInt32||int64(r.Type)>math.MaxInt32||r.StatusCode!=nil&&(int64(*r.StatusCode)<math.MinInt32||int64(*r.StatusCode)>math.MaxInt32){return errors.New("historical INTEGER column out of range")}
   for i,v:=range rowArgs(r,seq){
    converted,e:=driver.DefaultParameterConverter.ConvertValue(v);if e!=nil{return fmt.Errorf("historical appender column %d: %w",i+1,e)}
    values[i]=converted
   }
   if e:=app.AppendRow(values[:]...);e!=nil{return fmt.Errorf("historical appender: %w",e)}
  }
  return ctx.Err()
 })
}

// Durations belong to the last successfully published page only. PG read
// includes connect, transaction, decode and commit. Pacing, gate admission
// and engine teardown are measured separately; OtherMS is the residual.
type bulkPageTiming struct{
 PGReadMS int64 `json:"pg_read_ms"`
 SourcePaceMS int64 `json:"source_pace_ms"`
 GateWaitMS int64 `json:"gate_wait_ms"`
 StagePaceMS int64 `json:"stage_pace_ms"`
 CleanupMS int64 `json:"cleanup_ms"`
 EngineOpenMS int64 `json:"engine_open_ms"`
 StageMS int64 `json:"stage_ms"`
 CompareMS int64 `json:"compare_ms"`
 ParquetMS int64 `json:"parquet_ms"`
 VerifyMS int64 `json:"verify_ms"`
 PublishMS int64 `json:"publish_ms"`
 TotalMS int64 `json:"total_ms"`
 OtherMS int64 `json:"other_ms"`
}
func recordBulkDuration(target *bulkPageTiming,field string,start time.Time){
 if target==nil{return}
 ms:=time.Since(start).Milliseconds()
 switch field{
 case "source_pace":target.SourcePaceMS+=ms
 case "gate":target.GateWaitMS+=ms
 case "stage_pace":target.StagePaceMS+=ms
 case "cleanup":target.CleanupMS+=ms
 case "engine":target.EngineOpenMS+=ms
 case "stage":target.StageMS+=ms
 case "compare":target.CompareMS+=ms
 case "parquet":target.ParquetMS+=ms
 case "verify":target.VerifyMS+=ms
 case "publish":target.PublishMS+=ms
 }
}

func(t *bulkPageTiming) finalize(total time.Duration){
 t.TotalMS=total.Milliseconds()
 t.OtherMS=max(0,t.TotalMS-t.PGReadMS-t.SourcePaceMS-t.GateWaitMS-t.EngineOpenMS-t.StagePaceMS-t.StageMS-t.CompareMS-t.ParquetMS-t.VerifyMS-t.PublishMS-t.CleanupMS)
}

type bulkTimingSummary struct{
 Count int `json:"count"`
 Mean bulkPageTiming `json:"mean"`
 P95 bulkPageTiming `json:"p95"`
}
func(t *bulkPageTiming) fields()[]*int64{
 return []*int64{&t.PGReadMS,&t.SourcePaceMS,&t.GateWaitMS,&t.EngineOpenMS,&t.StagePaceMS,&t.StageMS,&t.CompareMS,&t.ParquetMS,&t.VerifyMS,&t.PublishMS,&t.CleanupMS,&t.OtherMS,&t.TotalMS}
}
// Nearest-rank P95 of each stage independently; stage percentiles are not additive.
func summarizeBulkTimings(samples []bulkPageTiming)*bulkTimingSummary{
 n:=len(samples);if n==0{return nil}
 out:=&bulkTimingSummary{Count:n}
 mean,p95:=out.Mean.fields(),out.P95.fields()
 values:=make([]int64,n)
 for i:=range mean{
  var sum int64
  for j:=range samples{v:=*samples[j].fields()[i];values[j]=v;sum+=v}
  sort.Slice(values,func(a,b int)bool{return values[a]<values[b]})
  *mean[i]=sum/int64(n);*p95[i]=values[(95*n+99)/100-1]
 }
 return out
}
