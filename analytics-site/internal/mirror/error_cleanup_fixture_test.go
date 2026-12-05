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

// Never run write tests against an existing source database. Only the
// explicitly named, separately created disposable fixture is accepted.
func TestErrorCleanupDisposableFixture(t *testing.T){
 dsn:=os.Getenv("ANALYTICS_TEST_ERROR_CLEANUP_DSN")
 if dsn==""||os.Getenv("ANALYTICS_TEST_ERROR_CLEANUP_ACK")!="disposable-fixture"{t.Skip("explicit disposable error cleanup fixture required")}
 cfg,e:=pgx.ParseConfig(dsn);require.NoError(t,e);require.Equal(t,"analytics_error_cleanup_fixture",cfg.Database)
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second);defer cancel()
 admin,e:=pgx.ConnectConfig(ctx,cfg);require.NoError(t,e);defer admin.Close(context.Background())
 // This fixture must be fresh; do not DROP a pre-existing table.
 _,e=admin.Exec(ctx,`CREATE TABLE public.logs (id bigint PRIMARY KEY,created_at bigint NOT NULL,type integer NOT NULL,content text NOT NULL);
 CREATE INDEX logs_created_id ON public.logs(created_at,id)`);require.NoError(t,e)
 const fp="status_code=503, No available providers"
 content:=fp+" (cch_session_id: sess_example)"
 start:=time.Now().Unix()-3600
 _,e=admin.Exec(ctx,`INSERT INTO public.logs VALUES (1,$1,5,$2),(2,$1,5,$3),(3,$1,2,$2),(4,$1,5,'status_code=429, Rate limit'),(5,$1,5,$2),(6,$1-100,5,$2),(7,$1,5,$2)`,start,content,fp+" (cch_session_id: sess_second)");require.NoError(t,e)
 source:=Source{DSN:dsn,LocalSite:"error-cleanup-fixture",IncludeText:false}
 identity,e:=source.Identity();require.NoError(t,e)
 rec:=errorCleanupRecord{ID:strings.Repeat("1",32),Source:identity,Fingerprint:fp,Start:start,End:start+100,State:"previewing",Phase:"scan",BatchSize:100,IntervalMS:1000}
 g:=&errorGovernance{dir:t.TempDir(),records:[]errorCleanupRecord{rec}}
 s:=&Server{opt:Options{Source:source,Mode:"mirror"},errLogs:g}
 // PG clustering works without any Store, snapshot or archived text.
 cluster:=errorClusterView{State:"running",Start:start,End:start+100,ScanStamp:start,BatchSize:100,IntervalMS:1000}
 g.cluster=cluster
 require.NoError(t,s.executeErrorClusters(ctx,cluster))
 grouped:=g.clusterView();require.EqualValues(t,6,grouped.Scanned);require.EqualValues(t,5,grouped.Total);require.EqualValues(t,2,grouped.Groups);require.EqualValues(t,cluster.End,grouped.ScanStamp)
 require.Equal(t,fp,grouped.Items[0].Fingerprint);require.EqualValues(t,4,grouped.Items[0].Count);require.True(t,grouped.Items[0].Cleanable)
 require.NoError(t,s.executeErrorPreview(ctx,rec))
 rec=g.current();require.EqualValues(t,4,rec.Count);require.EqualValues(t,6,rec.Scanned);require.NotEmpty(t,rec.PlanSHA256)
 var before int64
 require.NoError(t,admin.QueryRow(ctx,"SELECT count(*) FROM logs").Scan(&before));require.EqualValues(t,7,before,"preview must be read-only")
 _,e=admin.Exec(ctx,"UPDATE logs SET content='changed error' WHERE id=7");require.NoError(t,e)
 _,e=admin.Exec(ctx,"INSERT INTO logs VALUES(8,$1,5,$2)",start,content);require.NoError(t,e)
 // A competing row lock must not delay the batch or be counted as deleted.
 tx,e:=admin.Begin(ctx);require.NoError(t,e);defer tx.Rollback(context.Background())
 _,e=tx.Exec(ctx,"SELECT id FROM logs WHERE id=5 FOR UPDATE");require.NoError(t,e)
 require.NoError(t,g.update(func(r *errorCleanupRecord){r.State="running";r.Phase="delete"}))
 rec=g.current()
 require.NoError(t,s.executeErrorDelete(ctx,rec))
 got:=g.current();require.EqualValues(t,4,got.Processed);require.EqualValues(t,2,got.Deleted);require.EqualValues(t,2,got.Skipped);require.EqualValues(t,1,got.Batches);require.False(t,got.InFlight)
 require.NoError(t,tx.Rollback(ctx))
 rows,e:=admin.Query(ctx,"SELECT id FROM logs ORDER BY id");require.NoError(t,e)
 var ids []int64
 for rows.Next(){var id int64;require.NoError(t,rows.Scan(&id));ids=append(ids,id)}
 require.NoError(t,rows.Err());rows.Close()
 require.Equal(t,[]int64{3,4,5,6,7,8},ids,"consume, other errors, locked, outside window, changed and new rows must survive")
 // A tampered frozen plan must be rejected before connecting or deleting.
 require.NoError(t,os.WriteFile(errorPlanPath(g.dir,rec.ID),make([]byte,rec.Count*16),0600))
 require.EqualError(t,s.executeErrorDelete(ctx,rec),"ERROR_CLEANUP_REPREVIEW")
 // A rescan reflects actual PG survivors, not the historical archive.
 g.cluster=cluster;require.NoError(t,s.executeErrorClusters(ctx,cluster))
 grouped=g.clusterView();require.EqualValues(t,5,grouped.Scanned);require.EqualValues(t,4,grouped.Total);require.EqualValues(t,2,grouped.Items[0].Count);require.Equal(t,fp,grouped.Items[0].Fingerprint)
 // Force keyset pagination at a single timestamp; no duplicate or missed IDs.
 stamp:=start+200
 _,e=admin.Exec(ctx,`INSERT INTO public.logs SELECT i,$1,5,$2||i::text||')' FROM generate_series(100,204) AS i`,stamp,fp+" (cch_session_id: sess_");require.NoError(t,e)
 _,e=admin.Exec(ctx,`INSERT INTO public.logs VALUES(205,$1,2,$2),(206,$1,5,''),(207,$1,5,repeat('x',17000)),(208,$1,5,'status_code=401, api_key=sk-privateFixtureSecret123')`,stamp,content);require.NoError(t,e)
 cluster=errorClusterView{State:"running",Start:stamp,End:stamp+1,ScanStamp:stamp,BatchSize:100,IntervalMS:1000}
 g.cluster=cluster;require.NoError(t,s.executeErrorClusters(ctx,cluster))
 grouped=g.clusterView();require.EqualValues(t,109,grouped.Scanned);require.EqualValues(t,108,grouped.Total);require.EqualValues(t,2,grouped.Missing);require.EqualValues(t,2,grouped.Batches);require.EqualValues(t,105,grouped.Items[0].Count);require.Equal(t,fp,grouped.Items[0].Fingerprint);require.False(t,grouped.Items[1].Cleanable);require.NotContains(t,grouped.Items[1].Fingerprint,"privateFixtureSecret")
 require.NoError(t,admin.QueryRow(ctx,"SELECT count(*) FROM public.logs WHERE created_at=$1",stamp).Scan(&before));require.EqualValues(t,109,before,"PG clustering must never delete rows")
}
