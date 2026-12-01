package mirror

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestLogExportPartitionedCSV(t *testing.T) {
	for _, tt := range []struct {
		name string
		limit int
		bytes int64
		rows [][]string
		parts int
	}{
		{"empty", 2, 1024, nil, 1},
		{"exact row limit", 2, 1024, [][]string{{"一"},{"二"}}, 1},
		{"row overflow", 2, 1024, [][]string{{"一"},{"二"},{"三"}}, 2},
		{"exact byte limit", 10, 7, [][]string{{"x"}}, 1},
		{"encoded byte overflow", 10, 15, [][]string{{"中,文"},{"换\n行"},{"末"}}, 3},
	} {
		t.Run(tt.name,func(t *testing.T){
			var output bytes.Buffer
			dir:=t.TempDir()
			zipped,err:=writePartitionedCSV(context.Background(),&output,dir,[]string{"h"},tt.limit,tt.bytes,nil,func(emit func([]string)error)error{
				for _,row:=range tt.rows{if err:=emit(row);err!=nil{return err}};return nil
			})
			if err!=nil{t.Fatal(err)}
			if zipped!=(tt.parts>1){t.Fatalf("zip=%v",zipped)}
			parts:=[][]byte{output.Bytes()}
			if zipped{
				z,err:=zip.NewReader(bytes.NewReader(output.Bytes()),int64(output.Len()));if err!=nil{t.Fatal(err)}
				parts=nil
				for _,entry:=range z.File{
					r,err:=entry.Open();if err!=nil{t.Fatal(err)}
					b,err:=io.ReadAll(r);r.Close();if err!=nil{t.Fatal(err)}
					parts=append(parts,b)
				}
			}
			if len(parts)!=tt.parts{t.Fatalf("parts=%d want %d",len(parts),tt.parts)}
			var combined [][]string
			for _,part:=range parts{
				if int64(len(part))>tt.bytes{t.Fatalf("part too large: %d",len(part))}
				if !bytes.HasPrefix(part,[]byte{0xef,0xbb,0xbf}){t.Fatal("missing BOM")}
				rows,err:=csv.NewReader(bytes.NewReader(part[3:])).ReadAll();if err!=nil{t.Fatal(err)}
				if len(rows)==0||!reflect.DeepEqual(rows[0],[]string{"h"}){t.Fatal("missing header")}
				if len(rows)-1>tt.limit{t.Fatal("part row limit exceeded")}
				combined=append(combined,rows[1:]...)
			}
			if !reflect.DeepEqual(combined,tt.rows){t.Fatalf("rows=%#v want %#v",combined,tt.rows)}
			if files,err:=os.ReadDir(dir);err!=nil||len(files)!=0{t.Fatalf("temporary part leaked: %v %v",files,err)}
		})
	}
}

func TestLogExportPartitionCancellation(t *testing.T){
	ctx,cancel:=context.WithCancel(context.Background());defer cancel()
	var output bytes.Buffer
	dir:=t.TempDir()
	_,err:=writePartitionedCSV(ctx,&output,dir,[]string{"h"},1,1024,nil,func(emit func([]string)error)error{
		if err:=emit([]string{"first"});err!=nil{return err}
		cancel()
		return emit([]string{"second"})
	})
	if !errors.Is(err,context.Canceled){t.Fatalf("expected cancellation: %v",err)}
	if files,err:=os.ReadDir(dir);err!=nil||len(files)!=0{t.Fatalf("temporary part leaked: %v %v",files,err)}
}

func TestLogExportProductionLimits(t *testing.T){
 for _,tt:=range []struct{n,size,parts int}{{50000,0,1},{50001,0,2},{1100,65536,2}}{
  var out bytes.Buffer
  zipped,err:=writePartitionedCSV(context.Background(),&out,t.TempDir(),[]string{"h"},50000,64*1024*1024,nil,func(emit func([]string)error)error{
   suffix:=strings.Repeat("x",tt.size)
   for i:=0;i<tt.n;i++{if err:=emit([]string{strconv.Itoa(i)+suffix});err!=nil{return err}}
   return nil
  })
  if err!=nil{t.Fatal(err)}
  if zipped!=(tt.parts>1){t.Fatal("unexpected export format")}
  if zipped{
   z,err:=zip.NewReader(bytes.NewReader(out.Bytes()),int64(out.Len()));if err!=nil{t.Fatal(err)}
   if len(z.File)!=tt.parts{t.Fatalf("parts=%d want %d",len(z.File),tt.parts)}
   for _,f:=range z.File{if f.UncompressedSize64>64*1024*1024{t.Fatal("oversized part")}}
  }
 }
}
