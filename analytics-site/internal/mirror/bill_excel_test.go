package mirror

import (
 "archive/zip"
 "bytes"
 "context"
 "encoding/xml"
 "io"
 "os"
 "path/filepath"
 "strings"
 "testing"
)
func TestBillExcelStreamingPreservesTextAndStructure(t *testing.T){
 csv:=filepath.Join(t.TempDir(),"sample.csv")
 if e:=os.WriteFile(csv,[]byte("\ufeffID,model,quota\n12345678901234567890,=1+1,9007199254740993\n"),0600);e!=nil{t.Fatal(e)}
 var b bytes.Buffer
 if e:=streamBillWorkbook(context.Background(),&b,[]billExcelSheet{{"汇总",csv},{"2026-11-01",csv}});e!=nil{t.Fatal(e)}
 z,e:=zip.NewReader(bytes.NewReader(b.Bytes()),int64(b.Len()));if e!=nil{t.Fatal(e)}
 if len(z.File)!=6{t.Fatal("wrong workbook part count",len(z.File))}
 for _,f:=range z.File{
  r,e:=f.Open();if e!=nil{t.Fatal(e)}
  raw,e:=io.ReadAll(r);r.Close();if e!=nil{t.Fatal(e)}
  dec:=xml.NewDecoder(bytes.NewReader(raw))
  for{_,e=dec.Token();if e==io.EOF{break};if e!=nil{t.Fatalf("%s invalid XML: %v",f.Name,e)}}
  if strings.HasPrefix(f.Name,"xl/worksheets/"){
   s:=string(raw)
   if !strings.Contains(s,"12345678901234567890")||!strings.Contains(s,"9007199254740993")||!strings.Contains(s,`t="inlineStr"`)||strings.Contains(s,"<f>")||strings.Contains(s,"\ufeff"){t.Fatalf("unsafe or lossy sheet %s",s)}
  }
 }
 ctx,cancel:=context.WithCancel(context.Background());cancel()
 if e=streamBillWorkbook(ctx,io.Discard,[]billExcelSheet{{"汇总",csv}});e==nil{t.Fatal("ignored cancellation")}
 if excelColumn(1)!="A"||excelColumn(27)!="AA"||excelColumn(16384)!="XFD"{t.Fatal("column names")}
}
