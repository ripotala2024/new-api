package mirror

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The first part retains the historical daily filename and artifact ID.
// Additional parts are strictly ordered, independently checksummed CSVs.
func billPartStem(date string,part int)string{
	if part==1{return date}
	return fmt.Sprintf("%s-part-%03d",date,part)
}

func validBillDetailArtifact(a AnalyticsBillArtifact)bool{
	if a.Kind!="detail"||!strings.HasSuffix(a.Name,".csv"){return false}
	stem:=strings.TrimSuffix(a.Name,".csv")
	if a.ID!="detail-"+stem{return false}
	date,suffix,multi:=strings.Cut(stem,"-part-")
	parsed,e:=time.Parse(time.DateOnly,date)
	if e!=nil||parsed.Format(time.DateOnly)!=date{return false}
	if !multi{return stem==date}
	n,e:=strconv.Atoi(suffix)
	return e==nil&&n>=2&&stem==billPartStem(date,n)
}

// Hold only one CSV writer open. All parts in this day are private until
// publication; any failure deletes the entire day's staged output and releases
// its accounting. Empty days do not produce header-only files.
func writeBillDetailParts(ctx context.Context,dir,date string,partRows,maxBytes int64,budget *analyticsBillBudget,produce func(func([]string)error)error)(parts []AnalyticsBillArtifact,err error){
	if partRows<1||partRows>analyticsBillDetailPartLimit{return nil,errors.New("invalid bill detail part limit")}
	var w *analyticsBillFileWriter
	var cw *csv.Writer
	var rows int64
	var name string
	var completed []AnalyticsBillArtifact
	ok:=false
	defer func(){
		if ok{return}
		if w!=nil{w.discard();_ = os.Remove(filepath.Join(dir,name))}
		for _,a:=range completed{
			if e:=os.Remove(filepath.Join(dir,a.Name));e==nil{budget.release(a.Bytes)}
		}
	}()
	finish:=func()error{
		if w==nil{return nil}
		cw.Flush()
		if e:=cw.Error();e!=nil{return e}
		size,digest,e:=w.finish()
		if e!=nil{return e}
		completed=append(completed,AnalyticsBillArtifact{ID:"detail-"+strings.TrimSuffix(name,".csv"),Kind:"detail",Name:name,Rows:rows,Bytes:size,SHA256:digest})
		w=nil;cw=nil;rows=0
		return nil
	}
	err=produce(func(line []string)error{
		if e:=ctx.Err();e!=nil{return e}
		if w!=nil&&rows>=partRows{if e:=finish();e!=nil{return e}}
		if w==nil{
			if e:=checkFree(dir);e!=nil{return e}
			name=billPartStem(date,len(completed)+1)+".csv"
			var e error
			w,e=newAnalyticsBillBudgetWriter(filepath.Join(dir,name),maxBytes,budget)
			if e!=nil{return e}
			if _,e=w.Write([]byte{0xef,0xbb,0xbf});e!=nil{return e}
			cw=csv.NewWriter(w)
			header:=append(append([]string(nil),exportHeader...),"原始 quota")
			if e=cw.Write(header);e!=nil{return e}
		}
		if rows%4096==0{if e:=checkFree(dir);e!=nil{return e}}
		if e:=cw.Write(line);e!=nil{return e}
		rows++
		return nil
	})
	if err!=nil{return nil,err}
	if err=ctx.Err();err!=nil{return nil,err}
	if err=finish();err!=nil{return nil,err}
	ok=true
	return completed,nil
}
