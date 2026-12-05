package mirror

import (
 "context"
 "os"
 "strings"
 "testing"
 "time"

 "github.com/jackc/pgx/v5"
 "github.com/stretchr/testify/require"
)

// No real source data. Deliberately use only the existing ID primary key,
// with NO (created_at,id) index. Exercise local-only statistics, explicit
// legacy backfill, repeated local scans, and guarded candidate deletion.
func TestErrorCleanupDisposableFixture(t *testing.T){
 dsn:=os.Getenv("ANALYTICS_TEST_ERROR_CLEANUP_DSN")
 if dsn==""||os.Getenv("ANALYTICS_TEST_ERROR_CLEANUP_ACK")!="disposable-fixture"{t.Skip("explicit disposable error cleanup fixture required")}
 cfg,e:=pgx.ParseConfig(dsn);require.NoError(t,e);require.Equal(t,"analytics_error_cleanup_fixture",cfg.Database)
 ctx,cancel:=context.WithTimeout(context.Background(),120*time.Second);defer cancel()
 admin,e:=pgx.ConnectConfig(ctx,cfg);require.NoError(t,e);defer admin.Close(context.Background())
 _,e=admin.Exec(ctx,`CREATE TABLE public.logs (id bigint PRIMARY KEY,created_at bigint NOT NULL,type integer NOT NULL,content text NOT NULL,site text DEFAULT '',source_id bigint DEFAULT 0)`);require.NoError(t,e)
 const fp="status_code=503, No available providers"
 content:=fp+" (cch_session_id: sess_example)"
 start:=time.Now().Unix()-3600
 _,e=admin.Exec(ctx,`INSERT INTO public.logs(id,created_at,type,content) VALUES (1,$1,5,$2),(2,$1,5,$3),(3,$1,2,$2),(4,$1,5,'status_code=429, Rate limit'),(5,$1,5,$2),(6,$1-100,5,$2),(7,$1,5,$2)`,start,content,fp+" (cch_session_id: sess_second)");require.NoError(t,e)
 // Non-DELETE triggers need not block a point lookup or safe deletion.
 _,e=admin.Exec(ctx,`CREATE FUNCTION public.test_update_guard() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END';
 CREATE TRIGGER test_update_guard BEFORE UPDATE ON public.logs FOR EACH ROW EXECUTE FUNCTION public.test_update_guard()`);require.NoError(t,e)
 source:=Source{DSN:dsn,LocalSite:"error-cleanup-fixture",IncludeText:false}
 identity,e:=source.Identity();require.NoError(t,e)
 store,e:=NewStore(t.TempDir(),400,start);require.NoError(t,e)
 archive:=[]Row{
  {ID:1,CreatedAt:start,Type:5,Content:content},
  {ID:2,CreatedAt:start,Type:5,Content:fp+" (cch_session_id: sess_second)"},
  {ID:3,CreatedAt:start,Type:2,Content:content},
  {ID:4,CreatedAt:start,Type:5,Content:"status_code=429, Rate limit"},
  {ID:5,CreatedAt:start,Type:5,Content:content},
  {ID:7,CreatedAt:start,Type:5,Content:content},
 }
 for i:=range archive{require.NoError(t,archive[i].Normalize("common",source.LocalSite,false))}
 // Historic archive lacks fingerprint keys for two rows; recover only these
 // physical IDs, not an unbounded PG time-window scan.
 archive[4].Detail="{}";archive[4].RowHash=strings.Repeat("a",64)
 archive[5].Detail="{}";archive[5].RowHash=strings.Repeat("b",64)
 m,e:=store.Apply(ctx,map[string][]Row{"common":archive},nil,start+100,nil);require.NoError(t,e)
 g:=&errorGovernance{dir:t.TempDir()}
 s:=&Server{opt:Options{Source:source,Mode:"mirror"},errLogs:g,store:store}
 cluster:=errorClusterView{ID:strings.Repeat("1",32),Source:identity,Snapshot:m.ID,State:"running",Start:start,End:start+100,BatchSize:100,IntervalMS:1000}
 g.cluster=cluster;require.NoError(t,s.executeErrorClusters(ctx,cluster,m))
 grouped:=g.clusterView();require.EqualValues(t,5,grouped.Total);require.EqualValues(t,2,grouped.LegacyMissing);require.EqualValues(t,2,grouped.Items[0].Count)
 cluster.ID=strings.Repeat("2",32);cluster.Backfill=true
 g.cluster=cluster;require.NoError(t,s.executeErrorClusters(ctx,cluster,m))
 grouped=g.clusterView();require.EqualValues(t,2,grouped.Backfilled);require.Zero(t,grouped.LegacyMissing);require.Equal(t,fp,grouped.Items[0].Fingerprint);require.EqualValues(t,4,grouped.Items[0].Count)
 // A subsequent local-only query reuses cached historical labels.
 cluster.ID=strings.Repeat("3",32);cluster.Backfill=false
 g.cluster=cluster;require.NoError(t,s.executeErrorClusters(ctx,cluster,m))
 grouped=g.clusterView();require.Zero(t,grouped.Backfilled);require.Zero(t,grouped.LegacyMissing);require.EqualValues(t,4,grouped.Items[0].Count)
 rec:=errorCleanupRecord{ID:strings.Repeat("4",32),Source:identity,ClusterID:cluster.ID,CandidateEstimate:4,Fingerprint:fp,Start:start,End:start+100,State:"previewing",Phase:"local",BatchSize:100,IntervalMS:1000}
 g.records=[]errorCleanupRecord{rec}
 require.NoError(t,s.executeErrorPreview(ctx,rec))
 rec=g.current();require.EqualValues(t,4,rec.Count);require.EqualValues(t,4,rec.Scanned);require.EqualValues(t,4,rec.CandidateCount);require.NotEmpty(t,rec.PlanSHA256)
 var before int64
 require.NoError(t,admin.QueryRow(ctx,"SELECT count(*) FROM logs").Scan(&before));require.EqualValues(t,7,before,"preview must be read-only")
 _,e=admin.Exec(ctx,"UPDATE logs SET content='changed error' WHERE id=7");require.NoError(t,e)
 _,e=admin.Exec(ctx,"INSERT INTO logs(id,created_at,type,content) VALUES(8,$1,5,$2)",start,content);require.NoError(t,e)
 tx,e:=admin.Begin(ctx);require.NoError(t,e);defer tx.Rollback(context.Background())
 _,e=tx.Exec(ctx,"SELECT id FROM logs WHERE id=5 FOR UPDATE");require.NoError(t,e)
 require.NoError(t,g.update(func(r *errorCleanupRecord){r.State="running";r.Phase="delete"}))
 rec=g.current();require.NoError(t,s.executeErrorDelete(ctx,rec))
 got:=g.current();require.EqualValues(t,4,got.Processed);require.EqualValues(t,2,got.Deleted);require.EqualValues(t,2,got.Skipped);require.EqualValues(t,1,got.Batches);require.False(t,got.InFlight)
 require.NotEmpty(t,got.ReceiptScope);require.Empty(t,got.ReceiptWarning)
 require.NoError(t,tx.Rollback(ctx))
 rows,e:=admin.Query(ctx,"SELECT id FROM logs ORDER BY id");require.NoError(t,e)
 var ids []int64
 for rows.Next(){var id int64;require.NoError(t,rows.Scan(&id));ids=append(ids,id)}
 require.NoError(t,rows.Err());rows.Close()
 require.Equal(t,[]int64{3,4,5,6,7,8},ids,"consume, other errors, locked, outside window, changed and new rows survive")
 // Archive counts do not change when PG is cleaned. Preflight does.
 cluster.ID=strings.Repeat("5",32);g.cluster=cluster
 require.NoError(t,s.executeErrorClusters(ctx,cluster,m))
 require.EqualValues(t,4,g.clusterView().Items[0].Count)
 rec2:=errorCleanupRecord{ID:strings.Repeat("6",32),Source:identity,ClusterID:cluster.ID,CandidateEstimate:4,Fingerprint:fp,Start:start,End:start+100,State:"previewing",Phase:"local",BatchSize:100,IntervalMS:1000}
 g.records=[]errorCleanupRecord{rec2};require.NoError(t,s.executeErrorPreview(ctx,rec2))
 rec2=g.current();require.EqualValues(t,1,rec2.Count);require.EqualValues(t,4,rec2.CandidateCount)
 require.EqualValues(t,2,rec2.ReceiptSkipped);require.EqualValues(t,2,rec2.Scanned);require.Empty(t,rec2.ReceiptWarning)
 // A destructive trigger blocks only DELETE, not the preceding read check.
 _,e=admin.Exec(ctx,"CREATE TRIGGER test_delete_guard BEFORE DELETE ON public.logs FOR EACH ROW EXECUTE FUNCTION public.test_update_guard()");require.NoError(t,e)
 c,_,_,e:=errorCleanupConnect(ctx,source,false);require.NoError(t,e);closePGMaintenanceConn(c)
 _,_,_,e=errorCleanupConnect(ctx,source,true);require.EqualError(t,e,"ERROR_CLEANUP_WRITE_UNSAFE")
 _,e=admin.Exec(ctx,"DROP TRIGGER test_delete_guard ON public.logs");require.NoError(t,e)
 // A changed plan must never issue deletion.
 require.NoError(t,os.WriteFile(errorPlanPath(g.dir,rec2.ID),make([]byte,rec2.Count*16),0600))
 require.EqualError(t,s.executeErrorDelete(ctx,rec2),"ERROR_CLEANUP_REPREVIEW")

 // Scheduled rules reuse the same bounded local index and PG preflight.
 // Previously deleted rows, other 503 types, changed content and new rows
 // absent from the snapshot must not be deleted by the schedule.
 now:=time.Now().Unix()
 rule:=errorAutoRule{ID:errorAutoRuleID(identity,fp),Source:identity,Fingerprint:fp,Enabled:true,EnabledBy:"standalone_admin",IntervalMinutes:10,IncludeHistory:true,HistoryUntil:start+100,Floor:start,Cursor:start,Created:now,Updated:now}
 require.True(t,validErrorAutoRule(rule))
 g.autoRules=[]errorAutoRule{rule}
 s.opt.PGMaintenance.Enabled=true
 scheduled:=errorCleanupRecord{ID:strings.Repeat("7",32),RuleID:rule.ID,Trigger:"scheduled",Source:identity,Fingerprint:fp,Start:start,End:start+100,Created:now,State:"previewing",Phase:"local",BatchSize:100,IntervalMS:1000}
 g.records=[]errorCleanupRecord{scheduled}
 require.NoError(t,s.executeErrorAutoCleanup(ctx,scheduled,rule,m))
 result:=g.current()
 require.EqualValues(t,4,result.CandidateCount)
 require.EqualValues(t,2,result.ReceiptSkipped);require.EqualValues(t,2,result.Scanned)
 require.EqualValues(t,1,result.Count)
 require.EqualValues(t,1,result.Deleted)
 require.Zero(t,result.Skipped)
 rows,e=admin.Query(ctx,"SELECT id FROM logs ORDER BY id");require.NoError(t,e)
 ids=nil
 for rows.Next(){var id int64;require.NoError(t,rows.Scan(&id));ids=append(ids,id)}
 require.NoError(t,rows.Err());rows.Close()
 require.Equal(t,[]int64{3,4,6,7,8},ids)
 // On subsequent preflight only the changed-content row remains eligible
 // for a fresh lookup, not the three successfully deleted rows.
 rec3:=rec2;rec3.ID=strings.Repeat("8",32);rec3.Count=0;rec3.Scanned=0;rec3.ReceiptSkipped=0;rec3.State="previewing";rec3.Phase="local"
 g.records=[]errorCleanupRecord{rec3};require.NoError(t,s.executeErrorPreview(ctx,rec3))
 result=g.current();require.EqualValues(t,4,result.CandidateCount);require.EqualValues(t,3,result.ReceiptSkipped);require.EqualValues(t,1,result.Scanned);require.Zero(t,result.Count)
 // An explicit reset supports a same-instance data restore/reinsert.
 _,e=admin.Exec(ctx,"INSERT INTO logs(id,created_at,type,content) VALUES(1,$1,5,$2)",start,content);require.NoError(t,e)
 rec4:=rec3;rec4.ID=strings.Repeat("9",32);rec4.ForceRecheck=true
 g.records=[]errorCleanupRecord{rec4};require.NoError(t,s.executeErrorPreview(ctx,rec4))
 result=g.current();require.EqualValues(t,4,result.Scanned);require.Zero(t,result.ReceiptSkipped);require.EqualValues(t,1,result.Count)
 require.NoError(t,admin.QueryRow(ctx,"SELECT count(*) FROM logs WHERE id=1 AND type=5").Scan(&before));require.EqualValues(t,1,before,"forced recheck is read-only")
}
