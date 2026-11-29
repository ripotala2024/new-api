package mirror

import (
 "context"
 "os"
 "path/filepath"
 "strings"
)

func(r *AnalyticsBillRunner) writeBillExcel(ctx context.Context,dir string,artifacts []AnalyticsBillArtifact,budget *analyticsBillBudget)(AnalyticsBillArtifact,error){
 sheets:=[]billExcelSheet{}
 for _,a:=range artifacts{if a.Kind=="summary"{sheets=append(sheets,billExcelSheet{"汇总",filepath.Join(dir,a.Name)})}}
 for _,a:=range artifacts{if a.Kind==billGroupSummary||a.Kind==billTokenSummary{sheets=append(sheets,billExcelSheet{strings.TrimSuffix(a.Name,".csv"),filepath.Join(dir,a.Name)})}}
 for _,a:=range artifacts{if a.Kind=="detail"{sheets=append(sheets,billExcelSheet{strings.TrimSuffix(a.Name,".csv"),filepath.Join(dir,a.Name)})}}
 name:="账单.xlsx";path:=filepath.Join(dir,name)
 w,e:=newAnalyticsBillBudgetWriter(path,r.maxBytes,budget);if e!=nil{return AnalyticsBillArtifact{},e}
 keep:=false
 defer func(){if !keep{w.discard();_ = os.Remove(path)}}()
 if e=streamBillWorkbook(ctx,w,sheets);e!=nil{return AnalyticsBillArtifact{},e}
 bytes,digest,e:=w.finish();if e!=nil{return AnalyticsBillArtifact{},e};keep=true
 return AnalyticsBillArtifact{ID:"excel",Kind:"excel",Name:name,Bytes:bytes,SHA256:digest},nil
}
