package mirror

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxBillExcelDetailRows int64=2000000

// Summary sheets are included only in volume one, and always describe the
// complete bill. Detail parts are kept in the same order as the CSV archive.
func billExcelPlans(dir string,artifacts []AnalyticsBillArtifact,rowLimit int64) ([][]billExcelSheet,error){
	if rowLimit<1||rowLimit>maxBillExcelDetailRows{return nil,errors.New("invalid bill Excel volume limit")}
	first:=[]billExcelSheet{}
	for _,a:=range artifacts{if a.Kind=="summary"{first=append(first,billExcelSheet{"汇总",filepath.Join(dir,a.Name)})}}
	for _,a:=range artifacts{if a.Kind==billGroupSummary||a.Kind==billTokenSummary{first=append(first,billExcelSheet{strings.TrimSuffix(a.Name,".csv"),filepath.Join(dir,a.Name)})}}
	volumes:=[][]billExcelSheet{first}
	var rows int64
	for _,a:=range artifacts{
		if a.Kind!="detail"{continue}
		if !validBillDetailArtifact(a)||a.Rows<=0||a.Rows>rowLimit{return nil,errors.New("invalid detail part for Excel volume")}
		i:=len(volumes)-1
		if len(volumes[i])>=maxBillExcelSheets||rows>rowLimit-a.Rows{
			volumes=append(volumes,[]billExcelSheet{});i++;rows=0
		}
		volumes[i]=append(volumes[i],billExcelSheet{strings.TrimSuffix(a.Name,".csv"),filepath.Join(dir,a.Name)})
		rows+=a.Rows
	}
	return volumes,nil
}

// Return either all Excel volumes or none. On a later volume failure, remove
// the completed volumes too so no user mistakes a partial set for the full bill.
func(r *AnalyticsBillRunner) writeBillExcelVolumes(ctx context.Context,dir string,artifacts []AnalyticsBillArtifact,budget *analyticsBillBudget)([]AnalyticsBillArtifact,error){
	rowLimit:=r.excelVolumeRows
	if rowLimit<=0||rowLimit>maxBillExcelDetailRows{rowLimit=maxBillExcelDetailRows}
	volumes,e:=billExcelPlans(dir,artifacts,rowLimit)
	if e!=nil{return nil,e}
	completed:=[]AnalyticsBillArtifact{}
	ok:=false
	defer func(){
		if !ok{
			for _,a:=range completed{
				if e:=os.Remove(filepath.Join(dir,a.Name));e==nil{budget.release(a.Bytes)}
			}
		}
	}()
	for i,sheets:=range volumes{
		id,name:="excel","账单.xlsx"
		if i>0{id=fmt.Sprintf("excel-part-%03d",i+1);name=fmt.Sprintf("账单-part-%03d.xlsx",i+1)}
		artifact,e:=r.writeBillExcelVolume(ctx,dir,id,name,sheets,budget)
		if e!=nil{return nil,e}
		completed=append(completed,artifact)
	}
	ok=true
	return completed,nil
}

func(r *AnalyticsBillRunner) writeBillExcelVolume(ctx context.Context,dir,id,name string,sheets []billExcelSheet,budget *analyticsBillBudget)(AnalyticsBillArtifact,error){
	if e:=ctx.Err();e!=nil{return AnalyticsBillArtifact{},e}
	if e:=checkFree(dir);e!=nil{return AnalyticsBillArtifact{},e}
	path:=filepath.Join(dir,name)
	w,e:=newAnalyticsBillBudgetWriter(path,r.maxBytes,budget);if e!=nil{return AnalyticsBillArtifact{},e}
	keep:=false
	defer func(){if !keep{w.discard();_ = os.Remove(path)}}()
	if e=streamBillWorkbook(ctx,w,sheets);e!=nil{return AnalyticsBillArtifact{},e}
	bytes,digest,e:=w.finish();if e!=nil{return AnalyticsBillArtifact{},e};keep=true
	return AnalyticsBillArtifact{ID:id,Kind:"excel",Name:name,Bytes:bytes,SHA256:digest},nil
}
