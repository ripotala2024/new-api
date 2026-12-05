package mirror
import(
 "context"
 "encoding/csv"
 "errors"
 "fmt"
 "io"
 "strconv"
 "strings"
 "time"
)
var exportHeader=[]string{"时间","渠道","用户名","令牌名称","分组","类型","请求模型","实际模型","输入tokens","输出tokens","缓存tokens","缓存创建tokens","总花费","输入花费","输出花费","缓存读取花费","缓存创建花费","原价金额","专属倍率","用时(s)","首字时间(s)","流式","IP","请求ID"}
type Currency struct{QuotaPerUnit,Rate float64;Symbol string;Tokens bool}
func(c Currency)amount(usd float64)string{if c.Tokens{return fmt.Sprintf("%.2f",usd*c.QuotaPerUnit)};return fmt.Sprintf("%s%.6f",c.Symbol,usd*c.Rate)}
func safeCell(v string)string{trim:=strings.TrimLeft(v," \t\r\n");if strings.HasPrefix(trim,"=")||strings.HasPrefix(trim,"+")||strings.HasPrefix(trim,"-")||strings.HasPrefix(trim,"@"){return "'"+v};return v}
func csvRow(r Record,c Currency)[]string{
 d:=detailFields(r)
 n:=func(k string)string{return strconv.FormatInt(intValue(r[k]),10)};txt:=func(k string)string{return safeCell(textValue(r[k]))}
 typ:=map[int64]string{1:"充值",2:"消费",3:"管理",4:"系统",5:"错误",6:"退款"}[intValue(r["type"])];if typ==""{typ="未知"}
 channel:="";if id:=intValue(r["channel_id"]);id!=0{channel=strconv.FormatInt(id,10);if name:=textValue(r["channel_name"]);name!=""{channel=name+"("+channel+")"}}
 billing:=explainBilling(r,c)
 input,output,crs,cws,original,rt:=billingCSV(billing,c)
 frt:="";if f:=number(d,"frt");f>0{frt=fmt.Sprintf("%.2f",f/1000)};stream:="否";if v,ok:=r["is_stream"].(bool);ok&&v{stream="是"}
 return []string{time.Unix(intValue(r["created_at"]),0).In(tz).Format("2006-01-02 15:04:05"),safeCell(channel),txt("username"),txt("token_name"),txt("group_name"),typ,txt("model_name"),safeCell(textValue(d["upstream_model_name"])),n("prompt_tokens"),n("completion_tokens"),n("cache_tokens"),n("cache_creation_tokens"),billing.RecordedDisplay,input,output,crs,cws,original,rt,txt("use_time"),frt,stream,txt("ip"),txt("request_id")}
}
// exportRows retains the pinned snapshot and the original deterministic order.
func(s *Store) exportRows(ctx context.Context,m Manifest,q Query,c Currency,emit func([]string)error)error{
 budget:=&analyticsBillBudget{limit:48<<30}
 return s.exportRowsWithBudget(ctx,m,q,c,s.workRoot(),budget,emit)
}
func(s *Store) exportRowsWithBudget(ctx context.Context,m Manifest,q Query,c Currency,dir string,budget *analyticsBillBudget,emit func([]string)error)error{
 if q.Category!="common"||c.QuotaPerUnit<=0||c.Rate<=0{return errors.New("invalid CSV configuration")}
 p,e:=plan(q);if e!=nil{return e}
 release:=s.beginGCScope(m.ID);defer release()
 return s.exportOrderedRows(ctx,m,exportScanSpec{start:q.Start,end:q.End,predicate:p.Predicate,args:p.Args},dir,budget,func(r Record)error{
  return emit(csvRow(r,c))
 })
}
func(s *Store) Export(ctx context.Context,m Manifest,q Query,w io.Writer,c Currency)error{
 if _,e:=w.Write([]byte{0xef,0xbb,0xbf});e!=nil{return e}
 cw:=csv.NewWriter(w);if e:=cw.Write(exportHeader);e!=nil{return e}
 if e:=s.exportRows(ctx,m,q,c,cw.Write);e!=nil{return e};cw.Flush();return cw.Error()
}
func(s *Store) ExportPartitioned(ctx context.Context,m Manifest,q Query,w io.Writer,c Currency,dir string)(bool,error){
 return writePartitionedCSV(ctx,w,dir,exportHeader,50000,64*1024*1024,func()error{return checkFree(s.Root)},func(emit func([]string)error)error{
  return s.exportRows(ctx,m,q,c,emit)
 })
}
