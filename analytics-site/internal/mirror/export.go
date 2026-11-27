package mirror
import(
 "context"
 "database/sql"
 "encoding/csv"
 "encoding/json"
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
 d:=map[string]any{};_ = json.Unmarshal([]byte(textValue(r["detail"])),&d)
 n:=func(k string)string{return strconv.FormatInt(intValue(r[k]),10)};txt:=func(k string)string{return safeCell(textValue(r[k]))}
 typ:=map[int64]string{1:"充值",2:"消费",3:"管理",4:"系统",5:"错误",6:"退款"}[intValue(r["type"])];if typ==""{typ="未知"}
 channel:="";if id:=intValue(r["channel_id"]);id!=0{channel=strconv.FormatInt(id,10);if name:=textValue(r["channel_name"]);name!=""{channel=name+"("+channel+")"}}
 ratio:=number(d,"user_group_ratio");if ratio<=0{ratio=number(d,"group_ratio")};rt:="";if ratio>0{rt=fmt.Sprintf("%.2f",ratio)}
 input,output,crs,cws,original:="","","","",""
 if _,ok:=d["model_price"];ok&&number(d,"model_price")<0&&number(d,"model_ratio")>0{
  prompt:=floatValue(r["prompt_tokens"]);cached:=floatValue(r["cache_tokens"]);created:=floatValue(r["cache_creation_tokens"])
  claude,_:=d["claude"].(bool);if !claude&&textValue(d["usage_semantic"])!="anthropic"{prompt-=cached+created;if prompt<0{prompt=0}}
  price:=number(d,"model_ratio")*2;in:=prompt/1e6*price;out:=floatValue(r["completion_tokens"])/1e6*price*number(d,"completion_ratio");input=c.amount(in*ratio);output=c.amount(out*ratio)
  cr,cw:=0.0,0.0;if cached>0&&number(d,"cache_ratio")>0{cr=cached/1e6*price*number(d,"cache_ratio");crs=c.amount(cr*ratio)};if created>0&&number(d,"cache_creation_ratio")>0{cw=created/1e6*price*number(d,"cache_creation_ratio");cws=c.amount(cw*ratio)};original=c.amount(in+out+cr+cw)
 }
 frt:="";if f:=number(d,"frt");f>0{frt=fmt.Sprintf("%.2f",f/1000)};stream:="否";if v,ok:=r["is_stream"].(bool);ok&&v{stream="是"}
 return []string{time.Unix(intValue(r["created_at"]),0).In(tz).Format("2006-01-02 15:04:05"),safeCell(channel),txt("username"),txt("token_name"),txt("group_name"),typ,txt("model_name"),safeCell(textValue(d["upstream_model_name"])),n("prompt_tokens"),n("completion_tokens"),n("cache_tokens"),n("cache_creation_tokens"),c.amount(floatValue(r["quota"])/c.QuotaPerUnit),input,output,crs,cws,original,rt,txt("use_time"),frt,stream,txt("ip"),txt("request_id")}
}
func(s *Store) Export(ctx context.Context,m Manifest,q Query,w io.Writer,c Currency)error{
 if q.Category!="common"||c.QuotaPerUnit<=0||c.Rate<=0{return errors.New("invalid CSV configuration")}
 p,e:=plan(q);if e!=nil{return e}
 return s.Read(ctx,func(db *sql.DB)error{
  base:=s.relation(m,"common",q.Start,q.End,false);var n int64
  if e:=db.QueryRowContext(ctx,"SELECT count(*) FROM "+base+" WHERE "+p.Predicate,p.Args...).Scan(&n);e!=nil{return e};if n>50000{return errors.New("export exceeds 50000 rows; narrow the window")}
  rows,e:=db.QueryContext(ctx,"SELECT "+listColumns+",detail FROM "+base+" WHERE "+p.Predicate+" ORDER BY id DESC",p.Args...);if e!=nil{return e};defer rows.Close()
  if _,e=w.Write([]byte{0xef,0xbb,0xbf});e!=nil{return e};cw:=csv.NewWriter(w);if e=cw.Write(exportHeader);e!=nil{return e}
  cols,e:=rows.Columns();if e!=nil{return e};for rows.Next(){if e=ctx.Err();e!=nil{return e};vals:=make([]any,len(cols));dest:=make([]any,len(cols));for i:=range vals{dest[i]=&vals[i]};if e=rows.Scan(dest...);e!=nil{return e};r:=Record{};for i,k:=range cols{r[k]=vals[i]};if e=cw.Write(csvRow(r,c));e!=nil{return e}}
  if e=rows.Err();e!=nil{return e};cw.Flush();return cw.Error()
 })
}
