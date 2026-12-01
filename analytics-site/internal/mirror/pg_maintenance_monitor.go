package mirror

import(
 "context"
 "errors"
 "time"

 "github.com/jackc/pgx/v5"
)
type pgOnlineProgress struct{
 At int64 `json:"observed_at"`
 BackendPresent bool `json:"backend_present"`
 Phase string `json:"phase"`
 Operation string `json:"operation"`
 BlocksTotal int64 `json:"blocks_total"`
 BlocksScanned int64 `json:"blocks_scanned"`
 ActiveClients int64 `json:"active_clients"`
 BlockedClients int64 `json:"blocked_clients"`
 TargetDDLWaiters int64 `json:"target_ddl_waiters"`
 WaitType string `json:"wait_type"`
 MonitorFailures int `json:"monitor_failures"`
}
type pgMaintenanceExitedError struct{error}
func(e *pgMaintenanceExitedError)Unwrap()error{return e.error}
func pgMaintenanceBackendExited(err error)bool{var exited *pgMaintenanceExitedError;return errors.As(err,&exited)}
// pg_stat_activity only reports catalog metadata; never return SQL text,
// credentials or business row contents. pg_blocking_pids is evaluated only
// for client backends currently waiting on locks.
const pgOnlineProgressSQL=`WITH own AS (
 SELECT pid,wait_event_type FROM pg_stat_activity
 WHERE pid=$1 AND backend_start::text=$2 AND datname=current_database()
), waiting AS (
 SELECT pid FROM pg_stat_activity WHERE datname=current_database()
 AND backend_type='client backend' AND pid<>$1 AND pid<>pg_backend_pid()
 AND wait_event_type='Lock'
), v AS (
 SELECT 'vacuum'::text AS operation,phase,heap_blks_total AS total,heap_blks_scanned AS scanned
 FROM pg_stat_progress_vacuum WHERE pid=$1 AND relid=to_regclass('public.logs')
 UNION ALL
 SELECT 'analyze',phase,sample_blks_total,sample_blks_scanned
 FROM pg_stat_progress_analyze WHERE pid=$1 AND relid=to_regclass('public.logs')
)
SELECT EXISTS(SELECT 1 FROM own),
 COALESCE((SELECT operation FROM v LIMIT 1),''),
 COALESCE((SELECT phase FROM v LIMIT 1),''),
 COALESCE((SELECT total FROM v LIMIT 1),0),
 COALESCE((SELECT scanned FROM v LIMIT 1),0),
 (SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND backend_type='client backend' AND state='active' AND pid<>$1 AND pid<>pg_backend_pid()),
 (SELECT count(*) FROM waiting WHERE $1=ANY(pg_blocking_pids(pid))),
 (SELECT count(*) FROM pg_locks WHERE database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND relation=to_regclass('public.logs') AND pid<>$1 AND NOT granted AND mode IN ('ShareLock','ShareRowExclusiveLock','ExclusiveLock','AccessExclusiveLock')),
 COALESCE((SELECT wait_event_type FROM own),'')`
func readPGOnlineProgress(ctx context.Context,c *pgx.Conn,pid int32,start string)(v pgOnlineProgress,e error){
 ctx,cancel:=context.WithTimeout(ctx,3*time.Second);defer cancel()
 e=c.QueryRow(ctx,pgOnlineProgressSQL,pid,start).Scan(&v.BackendPresent,&v.Operation,&v.Phase,&v.BlocksTotal,&v.BlocksScanned,&v.ActiveClients,&v.BlockedClients,&v.TargetDDLWaiters,&v.WaitType)
 v.At=time.Now().Unix();return
}
func pgOnlineBlocking(v pgOnlineProgress)bool{return v.BlockedClients>0||v.TargetDDLWaiters>0}
func(s *Server) monitorPGOnline(ctx context.Context,c *pgx.Conn,pid int32,start string,cancel context.CancelFunc,done chan<- string){
 reason:=""
 defer func(){done<-reason}()
 ticker:=time.NewTicker(3*time.Second);defer ticker.Stop()
 failures,blocking:=0,0
 for{
  select{case <-ctx.Done():return;case <-ticker.C:}
  v,e:=readPGOnlineProgress(ctx,c,pid,start)
  if ctx.Err()!=nil{return}
  if e!=nil||!v.BackendPresent{
   failures++
   v=pgOnlineProgress{At:time.Now().Unix(),MonitorFailures:failures}
  }else{failures=0}
  if pgOnlineBlocking(v){blocking++}else{blocking=0}
  s.pgMaint.mu.Lock();s.pgMaint.progress=&v;s.pgMaint.mu.Unlock()
  if failures>=3{reason="PG_MAINTENANCE_MONITOR_LOST";cancel();return}
  if blocking>=2{reason="PG_MAINTENANCE_ONLINE_BLOCKING";cancel();return}
 }
}
func confirmPGMaintenanceExit(c *pgx.Conn,pid int32,start string)bool{
 ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second);defer cancel()
 ticker:=time.NewTicker(250*time.Millisecond);defer ticker.Stop()
 for{
  var present bool
  if e:=c.QueryRow(ctx,"SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid=$1 AND backend_start::text=$2)",pid,start).Scan(&present);e!=nil{return false}
  if !present{return true}
  select{case <-ctx.Done():return false;case <-ticker.C:}
 }
}
