package mirror

import (
 "archive/zip"
 "bufio"
 "context"
 "encoding/csv"
 "encoding/xml"
 "errors"
 "fmt"
 "io"
 "os"
 "path/filepath"
 "strings"
 "unicode/utf16"
)

const sheetNS="http://schemas.openxmlformats.org/spreadsheetml/2006/main"
const relNS="http://schemas.openxmlformats.org/officeDocument/2006/relationships"
const packageRelNS="http://schemas.openxmlformats.org/package/2006/relationships"
type billExcelSheet struct{Name,Path string}

// Write ordinary OOXML with one worksheet per CSV, streaming one row at a
// time. All cells are explicit inline strings: exact 64-bit identifiers and
// amounts survive Excel's 15-digit number precision and no formula runs.
// No external library or second warehouse query.
func streamBillWorkbook(ctx context.Context,out io.Writer,sheets []billExcelSheet)error{
 if len(sheets)==0||len(sheets)>367{return errors.New("invalid bill worksheet count")}
 archive:=zip.NewWriter(out)
 writePart:=func(name,content string)error{
  w,e:=archive.Create(name);if e!=nil{return e};_,e=io.WriteString(w,content);return e
 }
 const declaration=`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`
 var content,book,rels strings.Builder
 content.WriteString(declaration+`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`)
 book.WriteString(declaration+`<workbook xmlns="`+sheetNS+`" xmlns:r="`+relNS+`"><sheets>`)
 rels.WriteString(declaration+`<Relationships xmlns="`+packageRelNS+`">`)
 seen:=map[string]bool{}
 for i,s:=range sheets{
  if s.Name==""||len(utf16.Encode([]rune(s.Name)))>31||strings.ContainsAny(s.Name,"[]:*?/\\")||seen[strings.ToLower(s.Name)]{return errors.New("invalid bill worksheet name")}
  seen[strings.ToLower(s.Name)]=true
  n:=i+1
  fmt.Fprintf(&content,`<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`,n)
  book.WriteString(`<sheet name="`);if e:=xml.EscapeText(&book,[]byte(s.Name));e!=nil{return e}
  fmt.Fprintf(&book,`" sheetId="%d" r:id="rId%d"/>`,n,n)
  fmt.Fprintf(&rels,`<Relationship Id="rId%d" Type="%s/worksheet" Target="worksheets/sheet%d.xml"/>`,n,relNS,n)
 }
 content.WriteString("</Types>");book.WriteString("</sheets></workbook>");rels.WriteString("</Relationships>")
 for _,p:=range []struct{name,body string}{
  {"[Content_Types].xml",content.String()},
  {"_rels/.rels",declaration+`<Relationships xmlns="`+packageRelNS+`"><Relationship Id="rId1" Type="`+relNS+`/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
  {"xl/workbook.xml",book.String()},
  {"xl/_rels/workbook.xml.rels",rels.String()},
 }{if e:=writePart(p.name,p.body);e!=nil{return e}}
 for i,s:=range sheets{
  if e:=ctx.Err();e!=nil{return e}
  part,e:=archive.Create(fmt.Sprintf("xl/worksheets/sheet%d.xml",i+1));if e!=nil{return e}
  if e=streamBillWorksheet(ctx,part,s.Path);e!=nil{return e}
 }
 return archive.Close()
}
func streamBillWorksheet(ctx context.Context,out io.Writer,path string)error{
 f,e:=os.Open(path);if e!=nil{return e};defer f.Close()
 r:=csv.NewReader(bufio.NewReaderSize(f,64*1024));r.ReuseRecord=true
 // Propagate all output errors even when buffered.
 w:=bufio.NewWriterSize(out,64*1024)
 if _,e=w.WriteString(`<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="`+sheetNS+`"><sheetData>`);e!=nil{return e}
 for row:=1;;row++{
  if e=ctx.Err();e!=nil{return e}
  cells,e:=r.Read();if errors.Is(e,io.EOF){break};if e!=nil{return e}
  if row>1048576||len(cells)>16384{return errors.New("bill exceeds Excel worksheet limits")}
  if _,e=fmt.Fprintf(w,`<row r="%d">`,row);e!=nil{return e}
  for col,value:=range cells{
   if row==1&&col==0{value=strings.TrimPrefix(value,"\ufeff")}
   if len(utf16.Encode([]rune(value)))>32767{return errors.New("bill exceeds Excel cell length limit")}
   if strings.ContainsRune(value,0){return errors.New("bill contains invalid XML text")}
   if _,e=fmt.Fprintf(w,`<c r="%s%d" t="inlineStr"><is><t xml:space="preserve">`,excelColumn(col+1),row);e!=nil{return e}
   if e=xml.EscapeText(w,[]byte(value));e!=nil{return e}
   if _,e=w.WriteString("</t></is></c>");e!=nil{return e}
  }
  if _,e=w.WriteString("</row>");e!=nil{return e}
 }
 if _,e=w.WriteString("</sheetData></worksheet>");e!=nil{return e}
 return w.Flush()
}
func excelColumn(n int)string{
 var b [4]byte;i:=len(b)
 for n>0{n--;i--;b[i]=byte('A'+n%26);n/=26}
 return string(b[i:])
}
func(r *AnalyticsBillRunner) writeBillExcel(ctx context.Context,dir string,artifacts []AnalyticsBillArtifact,budget *analyticsBillBudget)(AnalyticsBillArtifact,error){
 sheets:=[]billExcelSheet{}
 for _,a:=range artifacts{if a.Kind=="summary"{sheets=append(sheets,billExcelSheet{"汇总",filepath.Join(dir,a.Name)})}}
 for _,a:=range artifacts{if a.Kind=="detail"{sheets=append(sheets,billExcelSheet{strings.TrimSuffix(a.Name,".csv"),filepath.Join(dir,a.Name)})}}
 name:="账单.xlsx";path:=filepath.Join(dir,name)
 w,e:=newAnalyticsBillBudgetWriter(path,r.maxBytes,budget);if e!=nil{return AnalyticsBillArtifact{},e}
 keep:=false
 defer func(){if !keep{w.discard();_ = os.Remove(path)}}()
 if e=streamBillWorkbook(ctx,w,sheets);e!=nil{return AnalyticsBillArtifact{},e}
 bytes,digest,e:=w.finish();if e!=nil{return AnalyticsBillArtifact{},e};keep=true
 return AnalyticsBillArtifact{ID:"excel",Kind:"excel",Name:name,Bytes:bytes,SHA256:digest},nil
}
