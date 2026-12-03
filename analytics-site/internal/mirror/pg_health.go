package mirror

import (
 "context"
 "encoding/json"
 "net/http"
 "time"

 "github.com/jackc/pgx/v5"
)

// Phase one is deliberately read-only. All SQL is an internal catalog
// allowlist; no endpoint accepts SQL, a DSN, a parameter value or a target
// database from the browser. The existing source connection is unchanged.
type pgHealthSection struct {
 OK bool `json:"ok"`
 Data json.RawMessage `json:"data,omitempty"`
 Error string `json:"error,omitempty"`
}
type pgHealthReport struct {
 CheckedAt int64 `json:"checked_at"`
 Connected bool `json:"connected"`
 RefreshDeferred bool `json:"refresh_deferred,omitempty"`
 SourceSite string `json:"source_site"`
 SourceIdentity string `json:"source_identity,omitempty"`
 Error string `json:"error,omitempty"`
 Sections map[string]pgHealthSection `json:"sections"`
 MaintenanceAdvice *pgMaintenanceAdvice `json:"maintenance_advice,omitempty"`
}
const pgHealthTTL = 30*time.Second
const pgHealthTimeout = 12*time.Second
var pgHealthQueries = []struct{name,sql string}{
 {"identity",`SELECT jsonb_build_object(
 'database',current_database(),'version',current_setting('server_version'),
 'version_num',current_setting('server_version_num')::int,
 'in_recovery',pg_is_in_recovery(),'read_only',current_setting('transaction_read_only')='on',
 'started_at',extract(epoch from pg_postmaster_start_time())::bigint,
 'full_activity_visibility',pg_has_role(current_user,'pg_read_all_stats','USAGE'),
 'pg_stat_statements_installed',EXISTS(SELECT 1 FROM pg_extension WHERE extname='pg_stat_statements'))`},
 {"settings",`SELECT COALESCE(jsonb_agg(jsonb_build_object(
 'name',name,'value',setting,'unit',unit,'source',source,'context',context,
 'min',min_val,'max',max_val,'pending_restart',pending_restart) ORDER BY name),'[]'::jsonb)
FROM pg_settings WHERE name IN (
 'shared_buffers','effective_cache_size','work_mem','maintenance_work_mem','max_connections',
 'max_parallel_workers','max_parallel_workers_per_gather','max_worker_processes',
 'random_page_cost','effective_io_concurrency','autovacuum','autovacuum_max_workers',
 'autovacuum_vacuum_threshold','autovacuum_vacuum_max_threshold','autovacuum_analyze_threshold',
 'autovacuum_vacuum_scale_factor','autovacuum_analyze_scale_factor',
 'autovacuum_vacuum_cost_delay','autovacuum_vacuum_cost_limit',
 'autovacuum_naptime','track_io_timing','shared_preload_libraries',
 'jit','default_statistics_target','dynamic_shared_memory_type')`},
 {"logs",`SELECT COALESCE((
 SELECT jsonb_build_object(
 'estimated_rows',CASE WHEN c.reltuples>=0 THEN c.reltuples::bigint END,
 'total_bytes',pg_total_relation_size(c.oid),'table_bytes',pg_relation_size(c.oid),
 'index_bytes',pg_indexes_size(c.oid),'pages',c.relpages,'visible_pages',c.relallvisible,
 'visible_pct',CASE WHEN c.relpages>0 THEN round(100.0*c.relallvisible/c.relpages,2) END,
 'live_rows',s.n_live_tup,'dead_rows',s.n_dead_tup,
 'modified_since_analyze',s.n_mod_since_analyze,
 'last_vacuum',extract(epoch from s.last_vacuum)::bigint,
 'last_autovacuum',extract(epoch from s.last_autovacuum)::bigint,
 'last_analyze',extract(epoch from s.last_analyze)::bigint,
 'last_autoanalyze',extract(epoch from s.last_autoanalyze)::bigint,
 'vacuum_count',s.vacuum_count,'autovacuum_count',s.autovacuum_count,
 'analyze_count',s.analyze_count,'autoanalyze_count',s.autoanalyze_count,
 'request_id_exists',EXISTS(SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='request_id' AND NOT a.attisdropped),
 'request_id_stats',CASE WHEN EXISTS(SELECT 1 FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attname='request_id' AND NOT a.attisdropped AND has_column_privilege(c.oid,a.attnum,'SELECT')) AND NOT row_security_active(c.oid)
 THEN EXISTS(SELECT 1 FROM pg_stats WHERE schemaname='public' AND tablename='logs' AND attname='request_id' AND NOT inherited) END,
 'autovacuum_options',COALESCE((SELECT jsonb_object_agg(option_name,option_value)
   FROM pg_options_to_table(c.reloptions) WHERE option_name IN
   ('autovacuum_enabled','autovacuum_vacuum_scale_factor','autovacuum_analyze_scale_factor',
    'autovacuum_vacuum_threshold','autovacuum_vacuum_max_threshold','autovacuum_analyze_threshold',
    'autovacuum_vacuum_cost_delay','autovacuum_vacuum_cost_limit')),'{}'::jsonb))
 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
 LEFT JOIN pg_stat_user_tables s ON s.relid=c.oid
 WHERE n.nspname='public' AND c.relname='logs' AND c.relkind IN ('r','p')
),'null'::jsonb)`},
 {"indexes",`WITH ix AS (
 SELECT i.*,t.relname AS table_name,c.relname AS index_name,am.amname
 FROM pg_index i JOIN pg_class t ON t.oid=i.indrelid
 JOIN pg_namespace n ON n.oid=t.relnamespace JOIN pg_class c ON c.oid=i.indexrelid
 JOIN pg_am am ON am.oid=c.relam
 WHERE n.nspname='public' AND t.relname IN ('logs','tasks')
), limited AS (
 SELECT * FROM ix ORDER BY table_name,index_name LIMIT 200
)
SELECT jsonb_build_object('total',(SELECT count(*) FROM ix),'items',COALESCE((
 SELECT jsonb_agg(jsonb_build_object(
 'table',i.table_name,'name',i.index_name,'method',i.amname,
 'valid',i.indisvalid AND i.indisready AND i.indislive,
 'partial',i.indpred IS NOT NULL,
 'keys',(SELECT jsonb_agg(COALESCE(a.attname::text,'(expression)') ORDER BY k.ord)
   FROM unnest(i.indkey::smallint[]) WITH ORDINALITY AS k(attnum,ord)
   LEFT JOIN pg_attribute a ON a.attrelid=i.indrelid AND a.attnum=k.attnum
   WHERE k.ord<=i.indnkeyatts),
 'scans',s.idx_scan,'size_bytes',pg_relation_size(i.indexrelid)) ORDER BY i.table_name,i.index_name)
 FROM limited i LEFT JOIN pg_stat_user_indexes s ON s.indexrelid=i.indexrelid
),'[]'::jsonb))`},
 {"activity",`WITH visibility AS (
 SELECT pg_has_role(current_user,'pg_read_all_stats','USAGE') AS full_access
), clients AS (
 SELECT backend_type,state,xact_start FROM pg_stat_activity WHERE pid<>pg_backend_pid()
)
SELECT jsonb_build_object(
 'full_visibility',v.full_access,
 'other_clients',(SELECT count(*) FROM clients WHERE backend_type='client backend'),
 'active_clients',CASE WHEN v.full_access THEN (SELECT count(*) FROM clients WHERE backend_type='client backend' AND state='active') END,
 'open_transactions',CASE WHEN v.full_access THEN (SELECT count(*) FROM clients WHERE backend_type='client backend' AND xact_start IS NOT NULL) END,
 'idle_in_transaction',CASE WHEN v.full_access THEN (SELECT count(*) FROM clients WHERE backend_type='client backend' AND state LIKE 'idle in transaction%') END,
 'active_autovacuum',CASE WHEN v.full_access THEN (SELECT count(*) FROM clients WHERE backend_type='autovacuum worker' AND state='active') END,
 'logs_conflicting_locks',(SELECT count(*) FROM pg_locks WHERE pid IS DISTINCT FROM pg_backend_pid()
    AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
    AND relation=to_regclass('public.logs')
    AND mode IN ('ShareUpdateExclusiveLock','ShareLock','ShareRowExclusiveLock','ExclusiveLock','AccessExclusiveLock')),
 'logs_vacuum_running',CASE WHEN v.full_access THEN EXISTS(SELECT 1 FROM pg_stat_progress_vacuum WHERE relid=to_regclass('public.logs') AND datname=current_database()) END
) FROM visibility v`},
}

func queryPGHealthSection(ctx context.Context,conn *pgx.Conn,sql string)pgHealthSection{
 // Separate transactions mean a permission failure in one section cannot
 // poison subsequent checks. There is no COUNT(*) over business tables.
 part,cancel:=context.WithTimeout(ctx,2*time.Second);defer cancel()
 tx,e:=conn.BeginTx(part,pgx.TxOptions{AccessMode:pgx.ReadOnly})
 if e!=nil{return pgHealthSection{Error:"READ_ONLY_TRANSACTION_FAILED"}}
 defer func(){closeCtx,done:=context.WithTimeout(context.Background(),time.Second);defer done();_ = tx.Rollback(closeCtx)}()
 if _,e=tx.Exec(part,"SET LOCAL statement_timeout = '1500ms'");e!=nil{return pgHealthSection{Error:"SECTION_UNAVAILABLE"}}
 if _,e=tx.Exec(part,"SET LOCAL search_path = pg_catalog, public");e!=nil{return pgHealthSection{Error:"SECTION_UNAVAILABLE"}}
 var raw []byte
 if e=tx.QueryRow(part,sql).Scan(&raw);e!=nil||!json.Valid(raw){return pgHealthSection{Error:"SECTION_UNAVAILABLE"}}
 return pgHealthSection{OK:true,Data:json.RawMessage(raw)}
}
func collectPGHealth(ctx context.Context,source Source)*pgHealthReport{
 out:=&pgHealthReport{SourceSite:source.LocalSite,Sections:map[string]pgHealthSection{}}
 defer func(){out.CheckedAt=time.Now().Unix()}()
 identity,e:=source.Identity();if e!=nil{out.Error="PG_SOURCE_UNAVAILABLE";return out}
 out.SourceIdentity=identity
 conn,e:=source.connect(ctx);if e!=nil{out.Error="PG_HEALTH_CONNECT_FAILED";return out}
 out.Connected=true
 defer func(){closeCtx,done:=context.WithTimeout(context.Background(),time.Second);defer done();_ = conn.Close(closeCtx)}()
 for _,q:=range pgHealthQueries{
  if ctx.Err()!=nil{out.Sections[q.name]=pgHealthSection{Error:"CHECK_TIMEOUT"};continue}
  out.Sections[q.name]=queryPGHealthSection(ctx,conn,q.sql)
 }
 return out
}
func(s *Server) pgHealth(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"PG_HEALTH_ADMIN_REQUIRED");return}
 if s.opt.Mode!="mirror"{fail(w,409,"PG_HEALTH_MIRROR_ONLY");return}
 // Do not add automatic polling or queue multiple probes against the source.
 // A short process-local cache also coalesces repeated operator refreshes.
 if !s.pgHealthMu.TryLock(){
  // During an exclusive maintenance task do not create competing PG
  // connections. Return the last immutable report with its original time,
  // or explicit unknown values if there has not been a successful probe.
  if last:=s.pgHealthLast.Load();last!=nil{
   copy:=*last;copy.RefreshDeferred=true;writeJSON(w,200,copy);return
  }
  writeJSON(w,200,&pgHealthReport{SourceSite:s.opt.Source.LocalSite,RefreshDeferred:true,Sections:map[string]pgHealthSection{}})
  return
 }
 defer s.pgHealthMu.Unlock()
 if last:=s.pgHealthLast.Load();last!=nil&&time.Since(time.Unix(last.CheckedAt,0))<pgHealthTTL{
  writeJSON(w,200,last);return
 }
 ctx,cancel:=context.WithTimeout(r.Context(),pgHealthTimeout);defer cancel()
 out:=collectPGHealth(ctx,s.opt.Source)
 var previousAnalyze *pgMaintenanceRecord
 if s.pgMaint!=nil{
  s.pgMaint.mu.Lock()
  previousAnalyze=lastConfirmedPGAnalyze(s.pgMaint.ledger.Records,out.SourceIdentity)
  s.pgMaint.mu.Unlock()
 }
 advice:=assessPGMaintenance(out.Sections["logs"],out.Sections["settings"],time.Now(),previousAnalyze)
 out.MaintenanceAdvice=&advice
 // A navigation-aborted request should not poison the next actual visit.
 if r.Context().Err()==nil{s.pgHealthLast.Store(out)}
 writeJSON(w,200,out)
}
