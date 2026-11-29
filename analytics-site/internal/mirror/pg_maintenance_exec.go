package mirror

import (
 "context"
 "encoding/json"
 "errors"
 "time"

 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgconn"
 "github.com/jackc/pgx/v5/pgconn/ctxwatch"
)

func readPGMaintenanceTarget(ctx context.Context,conn *pgx.Conn)(v pgMaintenanceTarget,e error){
 // Ordinary logs table only; partitioned/shared/system relations are not
 // covered by the verified maintenance script.
 e=conn.QueryRow(ctx,`SELECT current_database(),COALESCE(inet_server_addr()::text,'local'),
 d.oid::text,c.oid::text,extract(epoch FROM pg_postmaster_start_time())::text,
 COALESCE(inet_server_port(),0),current_setting('server_version_num')::int,NOT pg_is_in_recovery(),
 EXISTS(SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='request_id' AND NOT a.attisdropped)
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 JOIN pg_database d ON d.datname=current_database()
 WHERE n.nspname='public' AND c.relname='logs' AND c.relkind='r' AND NOT c.relisshared`).Scan(&v.Database,&v.Address,&v.DatabaseOID,&v.LogsOID,&v.PostmasterStarted,&v.Port,&v.Version,&v.Primary,&v.RequestID)
 if e!=nil||!v.Primary||v.Version<150000||!v.RequestID{return pgMaintenanceTarget{},errors.New("PG_MAINTENANCE_TARGET_INVALID")}
 return v,nil
}
func validatePGMaintenanceEndpoint(source Source,body pgMaintenanceRequest)error{
 cfg,e:=pgx.ParseConfig(source.DSN)
 if e!=nil||!body.matchesEndpoint(cfg.Host,cfg.Port,cfg.Database){return errors.New("PG_MAINTENANCE_TARGET_MISMATCH")}
 return nil
}
func readPGMaintenanceSystemID(ctx context.Context,c *pgx.Conn)(string,error){
 var id string
 // Read from the actual backend, never from DSN or an operator assertion.
 // The operator independently obtained the expected ID. Permission or
 // query failure is not evidence that the target matches.
 if e:=c.QueryRow(ctx,"SELECT system_identifier::text FROM pg_catalog.pg_control_system()").Scan(&id);e!=nil||!validPGSystemID(id){
  return "",errors.New("PG_MAINTENANCE_SYSTEM_ID_UNAVAILABLE")
 }
 return id,nil
}
func verifyPGMaintenanceSystem(ctx context.Context,c *pgx.Conn,body *pgMaintenanceRequest)error{
 id,e:=readPGMaintenanceSystemID(ctx,c);if e!=nil{return e}
 return checkPGMaintenanceSystemID(body.TargetSystemID,id)
}
// Verify the SAME read-only path used later to review a task. This happens
// before any durable hold or maintenance login, so missing narrowly scoped
// read permission or a mistyped target does not strand the operator.
func probePGMaintenanceSource(ctx context.Context,source Source,expectedSystemID string)(pgMaintenanceTarget,error){
 c,e:=source.connect(ctx)
 if e!=nil{return pgMaintenanceTarget{},errors.New("PG_MAINTENANCE_SOURCE_UNAVAILABLE")}
 defer closePGMaintenanceConn(c)
 if _,e=c.Exec(ctx,"SET search_path=pg_catalog");e!=nil{return pgMaintenanceTarget{},errors.New("PG_MAINTENANCE_TARGET_INVALID")}
 if e=pgMaintenanceDirectBackend(ctx,c);e!=nil{return pgMaintenanceTarget{},e}
 target,e:=readPGMaintenanceTarget(ctx,c);if e!=nil{return pgMaintenanceTarget{},e}
 id,e:=readPGMaintenanceSystemID(ctx,c);if e!=nil{return pgMaintenanceTarget{},e}
 if e=checkPGMaintenanceSystemID(expectedSystemID,id);e!=nil{return pgMaintenanceTarget{},e}
 return target,nil
}
func validatePGMaintenanceLogin(source Source,body pgMaintenanceRequest,policy pgMaintenanceConfig)error{
 cfg,e:=pgx.ParseConfig(source.DSN)
 if e!=nil{return errors.New("PG_MAINTENANCE_TARGET_INVALID")}
 if cfg.User==body.User&&!policy.permitsSourceRole(body.Environment){return errors.New("PG_MAINTENANCE_SEPARATE_ROLE_REQUIRED")}
 for _,f:=range cfg.Fallbacks{if f.Host!=cfg.Host||f.Port!=cfg.Port{return errors.New("PG_MAINTENANCE_MULTIPLE_TARGETS")}}
 if policy.Transport!="trusted-private-network"&&(cfg.TLSConfig==nil||cfg.TLSConfig.InsecureSkipVerify||cfg.TLSConfig.ServerName==""){return errors.New("PG_MAINTENANCE_VERIFIED_TLS_REQUIRED")}
 return nil
}
func connectPGMaintenance(ctx context.Context,source Source,body *pgMaintenanceRequest,policy pgMaintenanceConfig,warning *bool)(*pgx.Conn,error){
 if e:=validatePGMaintenanceEndpoint(source,*body);e!=nil{return nil,e}
 if e:=validatePGMaintenanceLogin(source,*body,policy);e!=nil{return nil,e}
 cfg,e:=pgx.ParseConfig(source.DSN);if e!=nil{return nil,errors.New("PG_MAINTENANCE_TARGET_INVALID")}
 cfg.User=body.User;cfg.Password=body.Password;cfg.Fallbacks=nil;cfg.ConnectTimeout=5*time.Second
 body.Password=""
 cfg.OnNotice=func(_ *pgconn.PgConn,n *pgconn.Notice){if n.Severity=="WARNING"||n.SeverityUnlocalized=="WARNING"{*warning=true}}
 cfg.BuildContextWatcherHandler=func(c *pgconn.PgConn) ctxwatch.Handler{return &pgconn.CancelRequestContextWatcherHandler{Conn:c,CancelRequestDelay:0,DeadlineDelay:2*time.Second}}
 cfg.RuntimeParams=map[string]string{"application_name":pgMaintenanceApp,"default_transaction_read_only":"on","statement_timeout":"5000","lock_timeout":"750","search_path":"pg_catalog","client_min_messages":"warning"}
 conn,e:=pgx.ConnectConfig(ctx,cfg)
 if e!=nil{return nil,errors.New("PG_MAINTENANCE_LOGIN_FAILED")}
 return conn,nil
}
func closePGMaintenanceConn(c *pgx.Conn){
 ctx,cancel:=context.WithTimeout(context.Background(),2*time.Second);defer cancel()
 _=c.Close(ctx)
}
func pgMaintenanceDirectBackend(ctx context.Context,c *pgx.Conn)error{
 var pid int64
 if e:=c.QueryRow(ctx,"SELECT pg_backend_pid()::bigint").Scan(&pid);e!=nil||pid!=int64(c.PgConn().PID()){return errors.New("PG_MAINTENANCE_DIRECT_CONNECTION_REQUIRED")}
 return nil
}
func pgMaintenanceRoleAllowed(ctx context.Context,c *pgx.Conn,user string,version int)error{
 if e:=pgMaintenanceDirectBackend(ctx,c);e!=nil{return e}
 var identity,visibility,allowed,canInspect bool
 e:=c.QueryRow(ctx,`SELECT current_user=session_user AND current_user::text=$1,
 pg_has_role(current_user,'pg_read_all_stats','USAGE'),
 (pg_has_role(current_user,t.relowner,'USAGE') OR pg_has_role(current_user,d.datdba,'USAGE')),
 (has_column_privilege(t.oid,'request_id','SELECT') AND NOT row_security_active(t.oid))
 FROM pg_class t JOIN pg_namespace n ON n.oid=t.relnamespace JOIN pg_database d ON d.datname=current_database()
 WHERE n.nspname='public' AND t.relname='logs'`,user).Scan(&identity,&visibility,&allowed,&canInspect)
 if e!=nil||!identity||!visibility||!canInspect{return errors.New("PG_MAINTENANCE_ROLE_INSUFFICIENT")}
 if !allowed&&version>=170000{
  if e=c.QueryRow(ctx,"SELECT has_table_privilege('public.logs','MAINTAIN')").Scan(&allowed);e!=nil{return errors.New("PG_MAINTENANCE_ROLE_INSUFFICIENT")}
 }
 if !allowed{return errors.New("PG_MAINTENANCE_ROLE_INSUFFICIENT")}
 return nil
}
func pgMaintenanceQuiet(ctx context.Context,c *pgx.Conn)error{
 var quiet bool
 e:=c.QueryRow(ctx,`SELECT
 pg_has_role(current_user,'pg_read_all_stats','USAGE') AND
 NOT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid<>pg_backend_pid() AND
  ((backend_type='client backend' AND (state='active' OR xact_start IS NOT NULL OR application_name=$1))
   OR (backend_type='autovacuum worker' AND state='active')))
 AND NOT EXISTS(SELECT 1 FROM pg_locks
  WHERE pid IS DISTINCT FROM pg_backend_pid()
    AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
    AND relation=to_regclass('public.logs')
    AND mode IN ('ShareUpdateExclusiveLock','ShareLock','ShareRowExclusiveLock','ExclusiveLock','AccessExclusiveLock'))`,pgMaintenanceApp).Scan(&quiet)
 if e!=nil||!quiet{return errors.New("PG_MAINTENANCE_NOT_QUIET")}
 return nil
}
func pgMaintenanceLogs(ctx context.Context,c *pgx.Conn)(json.RawMessage,error){
 for _,q:=range pgHealthQueries{if q.name=="logs"{
  section:=queryPGHealthSection(ctx,c,q.sql)
  if section.OK&&string(section.Data)!="null"{return section.Data,nil}
 }}
 return nil,errors.New("PG_MAINTENANCE_VERIFY_FAILED")
}
func(s *Server) executePGMaintenance(ctx context.Context,body *pgMaintenanceRequest)error{
 m:=s.pgMaint
 if e:=validatePGMaintenanceEndpoint(s.opt.Source,*body);e!=nil{return e}
 // Recheck the read-only target after asynchronous admission; never
 // replace the recorded identity if the endpoint was redirected meanwhile.
 probeCtx,done:=context.WithTimeout(ctx,8*time.Second)
 target,e:=probePGMaintenanceSource(probeCtx,s.opt.Source,body.TargetSystemID)
 done()
 if e!=nil{return e}
 if target.Database!=body.TargetDatabase{return errors.New("PG_MAINTENANCE_TARGET_MISMATCH")}
 m.mu.Lock()
 rec:=m.ledger.Records[0]
 m.mu.Unlock()
 if e=checkPGMaintenanceReviewIdentity(rec.TargetSystemID,rec.TargetFingerprint,body.TargetSystemID,target.fingerprint());e!=nil{return e}
 if e=m.phase("authorization");e!=nil{return e}
 loginCtx,done:=context.WithTimeout(ctx,8*time.Second)
 warning:=false
 c,e:=connectPGMaintenance(loginCtx,s.opt.Source,body,s.opt.PGMaintenance,&warning)
 done()
 // Do not retain the submitted secret in the request/audit/job state.
 user,action:=body.User,body.Action;body.Password="";body.User=""
 if e!=nil{return e}
 defer closePGMaintenanceConn(c)
 current,e:=readPGMaintenanceTarget(ctx,c)
 if e!=nil||current!=target{return errors.New("PG_MAINTENANCE_SOURCE_CHANGED")}
 if e=pgMaintenanceRoleAllowed(ctx,c,user,target.Version);e!=nil{return e}
 if e=verifyPGMaintenanceSystem(ctx,c,body);e!=nil{return e}
 var locked bool
 if e=c.QueryRow(ctx,"SELECT pg_try_advisory_lock($1)",int64(761955330078911124)).Scan(&locked);e!=nil||!locked{return errors.New("PG_MAINTENANCE_LOCK_BUSY")}
 if e=pgMaintenanceQuiet(ctx,c);e!=nil{return e}
 before,e:=pgMaintenanceLogs(ctx,c);if e!=nil{return e}
 if e=m.update(func(r *pgMaintenanceRecord){r.Before=before;r.Phase="preflight_complete"});e!=nil{return e}
 commands:=pgMaintenanceCommands(action)
 if len(commands)==0{return errors.New("INVALID_PG_MAINTENANCE_REQUEST")}
 for _,phase:=range commands{
  if ctx.Err()!=nil{return errors.New("PG_MAINTENANCE_CANCELED")}
  // Recheck on the SAME backend before every allowed operation. Never
  // reconnect after a lost session or try another server.
  current,e=readPGMaintenanceTarget(ctx,c)
  if e!=nil||current!=target{return errors.New("PG_MAINTENANCE_SOURCE_CHANGED")}
  if e=pgMaintenanceRoleAllowed(ctx,c,user,target.Version);e!=nil{return e}
  if e=verifyPGMaintenanceSystem(ctx,c,body);e!=nil{return e}
  if e=pgMaintenanceQuiet(ctx,c);e!=nil{return e}
  if e=m.phase(phase);e!=nil{return e}
  if _,e=c.Exec(ctx,"SET default_transaction_read_only = off");e!=nil{return errors.New("PG_MAINTENANCE_WRITE_SESSION_FAILED")}
  sql:=pgMaintenanceSQL(phase)
  warning=false
  for _,statement:=range sql{
   if ctx.Err()!=nil{return errors.New("PG_MAINTENANCE_CANCELED")}
   if _,e=c.Exec(ctx,statement);e!=nil||warning{
    if phase=="vacuum"{return errors.New("PG_MAINTENANCE_VACUUM_UNCONFIRMED")}
    return errors.New("PG_MAINTENANCE_ANALYZE_UNCONFIRMED")
   }
  }
  if e=m.update(func(r *pgMaintenanceRecord){if phase=="vacuum"{r.VacuumComplete=true}else{r.AnalyzeComplete=true}});e!=nil{return e}
  if _,e=c.Exec(ctx,"SET statement_timeout = '5000ms'");e!=nil{return errors.New("PG_MAINTENANCE_VERIFY_FAILED")}
  if _,e=c.Exec(ctx,"SET default_transaction_read_only = on");e!=nil{return errors.New("PG_MAINTENANCE_VERIFY_FAILED")}
 }
 if e=m.phase("verify");e!=nil{return e}
 after,e:=pgMaintenanceLogs(ctx,c);if e!=nil{return e}
 if e=m.update(func(r *pgMaintenanceRecord){r.After=after});e!=nil{return e}
 if action!="vacuum"{
  var v struct{RequestIDStats *bool `json:"request_id_stats"`}
  if json.Unmarshal(after,&v)!=nil||v.RequestIDStats==nil||!*v.RequestIDStats{return errors.New("PG_MAINTENANCE_VERIFY_FAILED")}
 }
 return nil
}
func verifyPGMaintenanceStopped(ctx context.Context,source Source,targetFingerprint,expectedSystemID string)error{
 if e:=validatePGMaintenanceReviewEvidence(expectedSystemID,targetFingerprint);e!=nil{return e}
 c,e:=source.connect(ctx);if e!=nil{return errors.New("PG_MAINTENANCE_SOURCE_UNAVAILABLE")}
 defer closePGMaintenanceConn(c)
 if _,e=c.Exec(ctx,"SET search_path=pg_catalog");e!=nil{return errors.New("PG_MAINTENANCE_TARGET_INVALID")}
 if e=pgMaintenanceDirectBackend(ctx,c);e!=nil{return e}
 target,e:=readPGMaintenanceTarget(ctx,c);if e!=nil{return e}
 actualID,e:=readPGMaintenanceSystemID(ctx,c);if e!=nil{return e}
 if e=checkPGMaintenanceReviewIdentity(expectedSystemID,targetFingerprint,actualID,target.fingerprint());e!=nil{return e}
 // Verify backend absence only AFTER identifying the original PG system.
 // Use the same connection; a subsequent connection could route elsewhere.
 // The advisory lock is a second conservative indication of a live task.
 var stopped bool
 if e=c.QueryRow(ctx,`SELECT NOT EXISTS(
  SELECT 1 FROM pg_catalog.pg_stat_activity WHERE application_name=$1 AND pid<>pg_backend_pid()
 ) AND NOT EXISTS(
  SELECT 1 FROM pg_catalog.pg_locks WHERE locktype='advisory'
  AND database=(SELECT oid FROM pg_catalog.pg_database WHERE datname=current_database())
  AND classid=($2::bigint >> 32)::oid AND objid=($2::bigint & 4294967295)::oid AND objsubid=1
 )`,pgMaintenanceApp,int64(761955330078911124)).Scan(&stopped);e!=nil||!stopped{return errors.New("PG_MAINTENANCE_BACKEND_STILL_PRESENT")}
 return nil
}
