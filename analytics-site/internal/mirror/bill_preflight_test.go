package mirror

import (
	"github.com/stretchr/testify/require"
	"context"
	"math"
	"testing"
	"time"
)

func TestAnalyticsBillDateRangeUsesBeijingHalfOpenDays(t *testing.T) {
	start, end, err := analyticsBillDateRange("2026-11-01", "2026-11-01")
	if err != nil {
		t.Fatal(err)
	}
	expectedStart := time.Date(2026, 11, 1, 0, 0, 0, 0, tz).Unix()
	if start != expectedStart || end-start != 24*60*60 {
		t.Fatalf("unexpected range: start=%d end=%d", start, end)
	}
}

func TestAnalyticsBillDateRangeRejectsInvalidOrOversizedPeriods(t *testing.T) {
	for _, tc := range [][2]string{
		{"2026-11-02", "2026-11-01"},
		{"bad", "2026-11-01"},
		{"2024-01-01", "2025-01-01"},
	} {
		if _, _, err := analyticsBillDateRange(tc[0], tc[1]); err == nil {
			t.Fatalf("expected invalid period for %v", tc)
		}
	}
}

func TestAnalyticsBillEstimateIsBounded(t *testing.T) {
	estimate := analyticsBillEstimate(100000)
	if estimate.Rows != 100000 || estimate.Bytes != 100000*768 || estimate.Seconds < 1 {
		t.Fatalf("unexpected estimate: %+v", estimate)
	}
	estimate = analyticsBillEstimate(math.MaxInt64)
	if estimate.Bytes != math.MaxInt64 || estimate.Seconds < 1 {
		t.Fatalf("overflow estimate: %+v", estimate)
	}
}

func TestBillPreflightChannelScope(t *testing.T) {
 ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second);defer cancel()
 from:=time.Date(2025,1,1,0,0,0,0,tz).Unix()
 s,err:=NewStore(t.TempDir(),400,from);require.NoError(t,err)
 rows:=[]Row{
  {ID:1,CreatedAt:from+1,Type:2,ChannelID:42,ChannelName:"Claude Direct",UserID:11,TokenID:21,Quota:100},
  {ID:2,CreatedAt:from+2,Type:2,ChannelID:43,ChannelName:"Other",UserID:11,TokenID:21,Quota:999},
  {ID:3,CreatedAt:from+3,Type:6,ChannelID:42,ChannelName:"Claude Direct",UserID:12,TokenID:22,Quota:20},
 }
 for i:=range rows{require.NoError(t,rows[i].Normalize("common","local",false))}
 m,err:=s.Apply(ctx,map[string][]Row{"common":rows},nil,from+86400,nil);require.NoError(t,err)
 scope:=AnalyticsBillScope{SnapshotID:m.ID,StartDate:"2025-01-01",EndDate:"2025-01-01",ChannelID:42,Currency:Currency{QuotaPerUnit:500000,Rate:6.9,Symbol:"¥"}}
 out,err:=s.BillPreflight(ctx,m,scope,time.Unix(from+86400,0));require.NoError(t,err)
 require.Equal(t,int64(2),out.Rows)
 require.Equal(t,int64(100),out.Consume)
 require.Equal(t,int64(20),out.Refund)
 require.Equal(t,int64(80),out.Net)
 scope.UserID=11
 out,err=s.BillPreflight(ctx,m,scope,time.Unix(from+86400,0));require.NoError(t,err)
 require.Equal(t,int64(1),out.Rows)
 require.Equal(t,int64(100),out.Net)
}
