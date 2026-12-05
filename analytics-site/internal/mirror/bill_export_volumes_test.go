package mirror

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBillExportDailyVolumesAndExactTotals(t *testing.T){
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
	defer cancel()
	start:=time.Date(2025,1,1,0,0,0,0,tz)
	end:=start.AddDate(0,0,3)
	store,err:=NewStore(t.TempDir(),128,start.Unix())
	require.NoError(t,err)
	rows:=[]Row{
		{ID:1,Type:2,CreatedAt:start.Unix()+1,UserID:2,Username:"用户",TokenID:3,TokenName:"令牌",GroupName:"组",ModelName:"m",Quota:100,RequestID:"a"},
		{ID:2,Type:2,CreatedAt:start.Unix()+2,UserID:2,Username:"用户",TokenID:3,TokenName:"令牌",GroupName:"组",ModelName:"m",Quota:200,RequestID:"b"},
		{ID:3,Type:6,CreatedAt:start.Unix()+3,UserID:2,Username:"用户",TokenID:3,TokenName:"令牌",GroupName:"组",ModelName:"m",Quota:30,RequestID:"c"},
		{ID:4,Type:2,CreatedAt:start.Unix()+4,UserID:2,Username:"用户",TokenID:3,TokenName:"令牌",GroupName:"组",ModelName:"m",Quota:400,RequestID:"d"},
		{ID:5,Type:2,CreatedAt:start.Unix()+5,UserID:2,Username:"用户",TokenID:3,TokenName:"令牌",GroupName:"组",ModelName:"m",Quota:500,RequestID:"e"},
		{ID:6,Type:6,CreatedAt:start.AddDate(0,0,2).Unix()+1,UserID:2,Username:"用户",TokenID:3,TokenName:"令牌",GroupName:"组",ModelName:"m",Quota:60,RequestID:"f"},
		{ID:7,Type:2,CreatedAt:start.Unix()+6,UserID:99,Quota:900,RequestID:"excluded"},
	}
	for i:=range rows{require.NoError(t,rows[i].Normalize("common","local",false))}
	m,err:=store.Apply(ctx,map[string][]Row{"common":rows},nil,end.Unix(),nil)
	require.NoError(t,err)
	jobs,err:=NewAnalyticsBillJobStore(store.Root)
	require.NoError(t,err)
	scope:=AnalyticsBillScope{SnapshotID:m.ID,StartDate:"2025-01-01",EndDate:"2025-01-03",UserID:2,TokenID:3,PreviewConfirmed:true,Currency:Currency{QuotaPerUnit:500000,Rate:6.9,Symbol:"¥"}}
	preview,err:=store.BillPreflight(ctx,m,scope,end)
	require.NoError(t,err)
	job,_,err:=jobs.CreateOrReuse(scope)
	require.NoError(t,err)
	runner,err:=NewAnalyticsBillRunner(store,jobs)
	require.NoError(t,err)
	runner.detailPartRows=2
	runner.excelVolumeRows=3
	require.NoError(t,runner.Run(ctx,job.ID))
	job,ok:=jobs.Get(job.ID)
	require.True(t,ok)
	require.Equal(t,analyticsBillStateSucceeded,job.State)
	require.Empty(t,job.ExcelWarning)
	require.Equal(t,int64(6),job.Rows)
	require.Equal(t,int64(1110),job.Quota)
	require.Equal(t,preview.Net,job.Quota)
	require.Equal(t,preview.Rows,job.Rows)
	var detailNames,excelNames,requests []string
	var rawQuotas []int64
	byID:=map[string]AnalyticsBillArtifact{}
	for _,a:=range job.Artifacts{
		require.NotContains(t,byID,a.ID)
		byID[a.ID]=a
		data,e:=os.ReadFile(filepath.Join(store.Root,a.Path))
		require.NoError(t,e)
		require.Equal(t,int64(len(data)),a.Bytes)
		require.Equal(t,digestBytes(data),a.SHA256)
		if a.Kind=="excel"{excelNames=append(excelNames,a.Name)}
		if a.Kind!="detail"{continue}
		require.True(t,validBillDetailArtifact(a))
		detailNames=append(detailNames,a.Name)
		require.True(t,bytes.HasPrefix(data,[]byte{0xef,0xbb,0xbf}))
		records,e:=csv.NewReader(strings.NewReader(strings.TrimPrefix(string(data),"\ufeff"))).ReadAll()
		require.NoError(t,e)
		require.Equal(t,int64(len(records)-1),a.Rows)
		require.LessOrEqual(t,a.Rows,int64(2))
		for _,r:=range records[1:]{
			requests=append(requests,r[len(r)-2])
			q,e:=strconv.ParseInt(r[len(r)-1],10,64)
			require.NoError(t,e)
			rawQuotas=append(rawQuotas,q)
		}
	}
	require.Equal(t,[]string{"2025-01-01.csv","2025-01-01-part-002.csv","2025-01-01-part-003.csv","2025-01-03.csv"},detailNames)
	require.Equal(t,[]string{"a","b","c","d","e","f"},requests)
	require.Equal(t,[]int64{100,200,30,400,500,60},rawQuotas)
	require.Equal(t,[]string{"账单.xlsx","账单-part-002.xlsx","账单-part-003.xlsx"},excelNames)
	// Recover old jobs' names even when the latest relevant file is a split part.
	legacy:=job
	legacy.Artifacts=[]AnalyticsBillArtifact{byID["detail-2025-01-01-part-003"]}
	legacy=billJobWithSubjectNames(store.Root,legacy)
	require.Equal(t,"用户",legacy.Scope.UserName)
	require.Equal(t,"令牌",legacy.Scope.TokenName)
	z,err:=zip.OpenReader(filepath.Join(store.Root,byID["archive"].Path))
	require.NoError(t,err)
	defer z.Close()
	read:=func(z *zip.ReadCloser,name string)[]byte{
		t.Helper()
		r,e:=z.Open(name)
		require.NoError(t,e)
		defer r.Close()
		raw,e:=io.ReadAll(r)
		require.NoError(t,e)
		return raw
	}
	var manifest analyticsBillManifest
	require.NoError(t,json.Unmarshal(read(z,"manifest.json"),&manifest))
	require.Equal(t,analyticsBillTotals{Rows:6,ConsumeQuota:1200,RefundQuota:90,NetQuota:1110},manifest.Totals)
	require.Len(t,manifest.Artifacts,7)
	for _,a:=range manifest.Artifacts{
		require.NotEqual(t,"excel",a.Kind)
		require.Equal(t,a.SHA256,digestBytes(read(z,a.Name)))
	}
	group,e:=csv.NewReader(strings.NewReader(strings.TrimPrefix(string(read(z,"分组汇总.csv")),"\ufeff"))).ReadAll()
	require.NoError(t,e)
	require.Equal(t,[]string{"6","1200","90","1110"},group[1][3:7])
	for i,id:=range []string{"excel","excel-part-002","excel-part-003"}{
		book,e:=zip.OpenReader(filepath.Join(store.Root,byID[id].Path))
		require.NoError(t,e)
		xml:=string(read(book,"xl/workbook.xml"))
		if i==0{require.Contains(t,xml,`name="汇总"`);require.Contains(t,xml,`name="2025-01-01"`)}
		if i==1{require.NotContains(t,xml,`name="汇总"`);require.Contains(t,xml,`name="2025-01-01-part-002"`);require.Contains(t,xml,`name="2025-01-01-part-003"`)}
		if i==2{require.Contains(t,xml,`name="2025-01-03"`)}
		require.NoError(t,book.Close())
	}
	// Use a fresh job store on a different confirmed scope with the same fact
	// data; force a derived Excel planning error, not a CSV/ZIP error.
	scope.TokenID=0
	job,_,err=jobs.CreateOrReuse(scope)
	require.NoError(t,err)
	runner.excelVolumeRows=1
	require.NoError(t,runner.Run(ctx,job.ID))
	job,ok=jobs.Get(job.ID)
	require.True(t,ok)
	require.Equal(t,analyticsBillStateSucceeded,job.State)
	require.Equal(t,"BILL_EXCEL_GENERATION_FAILED",job.ExcelWarning)
	require.Equal(t,int64(1110),job.Quota)
	foundArchive:=false
	for _,a:=range job.Artifacts{
		require.NotEqual(t,"excel",a.Kind)
		if a.Kind=="archive"{foundArchive=true;require.FileExists(t,filepath.Join(store.Root,a.Path))}
	}
	require.True(t,foundArchive)
	reloaded,e:=NewAnalyticsBillJobStore(store.Root)
	require.NoError(t,e)
	saved,ok:=reloaded.Get(job.ID)
	require.True(t,ok)
	require.Equal(t,job.ExcelWarning,saved.ExcelWarning)
}

func TestBillDetailPartFailureRemovesEarlierParts(t *testing.T){
	dir:=t.TempDir()
	budget:=&analyticsBillBudget{limit:1<<20}
	injected:=errors.New("injected scan failure")
	parts,err:=writeBillDetailParts(context.Background(),dir,"2025-01-01",1,1<<20,budget,func(emit func([]string)error)error{
		require.NoError(t,emit([]string{"one"}))
		require.NoError(t,emit([]string{"two"}))
		return injected
	})
	require.ErrorIs(t,err,injected)
	require.Empty(t,parts)
	require.Zero(t,budget.used)
	entries,e:=os.ReadDir(dir)
	require.NoError(t,e)
	require.Empty(t,entries)
}

func TestBillExcelLaterVolumeFailureDiscardsCompleteEarlierVolume(t *testing.T){
	dir:=t.TempDir()
	first:=AnalyticsBillArtifact{ID:"detail-2025-01-01",Kind:"detail",Name:"2025-01-01.csv",Rows:1}
	second:=AnalyticsBillArtifact{ID:"detail-2025-01-02",Kind:"detail",Name:"2025-01-02.csv",Rows:1}
	require.NoError(t,os.WriteFile(filepath.Join(dir,first.Name),[]byte("id\n1\n"),0600))
	budget:=&analyticsBillBudget{limit:1<<20}
	runner:=&AnalyticsBillRunner{maxBytes:1<<20,excelVolumeRows:1}
	parts,err:=runner.writeBillExcelVolumes(context.Background(),dir,[]AnalyticsBillArtifact{first,second},budget)
	require.Error(t,err)
	require.Empty(t,parts)
	require.Zero(t,budget.used)
	require.NoFileExists(t,filepath.Join(dir,"账单.xlsx"))
	require.NoFileExists(t,filepath.Join(dir,"账单-part-002.xlsx"))
	require.FileExists(t,filepath.Join(dir,first.Name))
}
