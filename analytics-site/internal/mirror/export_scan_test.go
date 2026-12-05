package mirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestExportShardsPreserveRevisionFilterAndOrder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, tz).Unix()
	end := start + 2*86400
	s, err := NewStore(t.TempDir(), 128, start)
	require.NoError(t, err)
	rows := []Row{
		{ID: 1, CreatedAt: start+5, Type: 2, ChannelID: 42, Quota: 10, RequestID: "old"},
		{ID: 2, CreatedAt: start+1, Type: 2, ChannelID: 42, Quota: 20, RequestID: "two"},
		{ID: 3, CreatedAt: start+86401, Type: 6, ChannelID: 42, Quota: 3, RequestID: "refund"},
		{ID: 4, CreatedAt: start+2, Type: 2, ChannelID: 42, Quota: 40, RequestID: "four"},
	}
	for i := range rows {
		require.NoError(t, rows[i].Normalize("common", "local", false))
	}
	old, err := s.Apply(ctx, map[string][]Row{"common": rows}, nil, end, nil)
	require.NoError(t, err)
	// The newest revision moves event 1 out of the selected channel; the
	// previous matching revision must never reappear in the export.
	update := Row{ID: 1, CreatedAt: start+5, Type: 2, ChannelID: 43, Quota: 100, RequestID: "new"}
	require.NoError(t, update.Normalize("common", "local", false))
	current, err := s.Apply(ctx, map[string][]Row{"common": {update}}, nil, end+60, nil)
	require.NoError(t, err)
	// Inflate only the copied manifest's size estimate to exercise the actual
	// multi-shard SQL and merge using a small deterministic Parquet fixture.
	for _, m := range []Manifest{old,current} {
		m.Files = append(m.Files[:0:0],m.Files...)
		for i := range m.Files {
			k,_,ok := pathKindDay(m.Files[i].Path)
			if ok && k=="common" {m.Files[i].Rows=32768}
		}
		spec := exportScanSpec{start:start,end:end,predicate:"channel_id = ?",args:[]any{int64(42)}}
		require.Greater(t,exportInitialParts(m,spec,128),1)
		for _, bill := range []bool{false,true} {
			spec.bill=bill
			var ids, quotas []int64
			budget:=&analyticsBillBudget{limit:32<<20}
			err=s.exportOrderedRows(ctx,m,spec,s.Root,budget,func(r Record)error{
				ids=append(ids,intValue(r["id"]))
				quotas=append(quotas,intValue(r["quota"]))
				return nil
			})
			require.NoError(t,err)
			require.Zero(t,budget.used)
			if m.ID==old.ID {
				if bill {
					require.Equal(t,[]int64{2,4,1,3},ids)
					require.Equal(t,[]int64{20,40,10,3},quotas)
				} else {
					require.Equal(t,[]int64{4,3,2,1},ids)
					require.Equal(t,[]int64{40,3,20,10},quotas)
				}
			} else if bill {
				require.Equal(t,[]int64{2,4,3},ids)
				require.Equal(t,[]int64{20,40,3},quotas)
			} else {
				require.Equal(t,[]int64{4,3,2},ids)
				require.Equal(t,[]int64{40,3,20},quotas)
			}
		}
	}
	scratch,err:=filepath.Glob(filepath.Join(s.Root,".export-runs-*"))
	require.NoError(t,err)
	require.Empty(t,scratch)
}

func TestExportRunResourceRetryDiscardsPartialRows(t *testing.T) {
	ctx:=context.Background()
	budget:=&analyticsBillBudget{limit:1<<20}
	set:=&exportRunSet{dir:t.TempDir(),budget:budget}
	var runs []exportRun
	err:=compareSegments(ctx,1,func(n,b int)error{
		run,e:=set.write(ctx,func(emit func(Record)error)error{
			if n==1 {
				require.NoError(t,emit(Record{"id":int64(99)}))
				return errors.New("Out of Memory Error: failed to allocate")
			}
			return emit(Record{"id":int64(2-b),"site":"local","source_id":int64(2-b),"quota":int64(9007199254740993),"frt_ms":nil})
		})
		if e!=nil {
			require.Zero(t,budget.used)
			_,statErr:=os.Stat(run.path)
			require.True(t,os.IsNotExist(statErr))
			return e
		}
		runs=append(runs,run)
		return nil
	})
	require.NoError(t,err)
	var ids []int64
	require.NoError(t,mergeExportRuns(ctx,runs,false,func(r Record)error{
		ids=append(ids,intValue(r["id"]))
		require.Equal(t,int64(9007199254740993),r["quota"])
		require.Contains(t,r,"frt_ms")
		require.Nil(t,r["frt_ms"])
		return nil
	}))
	require.Equal(t,[]int64{2,1},ids)
	for _,run:=range runs {require.NoError(t,set.remove(run))}
	require.Zero(t,budget.used)
	require.Zero(t,set.held)
}
