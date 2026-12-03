package mirror
import("context";"fmt";"time")
// SeedDemo is explicit synthetic fixture mode; never mixes with a source store.
func SeedDemo(ctx context.Context,s *Store)(Manifest,error){
 if m:=s.Current();m.ID!=""{return m,nil}
 now:=time.Now().Unix()-60;start:=todayStart(time.Unix(now,0))-6*86400
 batches:=map[string][]Row{}
 for i:=0;i<180;i++{
  at:=start+int64(i)*(now-start)/180
  typ:=2;if i%13==0{typ=5};if i%31==0{typ=1}
  quota:=int64(1000+i*37);if typ!=2{quota=0}
  u:=float64(i%17+1);f:=float64(200+i*7)
  row:=Row{ID:int64(i+1),CreatedAt:at,UserID:int64(i%8+1),Username:fmt.Sprintf("测试用户%02d",i%8+1),TokenID:int64(i%15+1),TokenName:fmt.Sprintf("demo-token-%02d",i%15+1),GroupName:[]string{"default","premium","test"}[i%3],ModelName:[]string{"demo-opus","demo-gpt","demo-flash"}[i%3],ChannelID:int64(i%4+1),ChannelName:fmt.Sprintf("测试渠道 %d",i%4+1),Type:typ,Quota:quota,PromptTokens:int64(5000+i*21),CompletionTokens:int64(400+i*3),UseTime:&u,FrtMS:&f,IsStream:true,IP:fmt.Sprintf("192.0.2.%d",i%12+1),RequestID:fmt.Sprintf("demo-req-%d",i),RawOther:fmt.Sprintf("{\"cache_tokens\":%d,\"group_ratio\":1,\"model_ratio\":2,\"model_price\":-1,\"completion_ratio\":4,\"cache_ratio\":0.1,\"status_code\":429}",3000+i*17)}
  if e:=row.Normalize("common","demo",false);e!=nil{return Manifest{},e};batches["common"]=append(batches["common"],row)
 }
 for i:=0;i<8;i++{
  at:=now-int64(i*120)
  for _,kind:=range []string{"login","drawing","task"}{
   row:=Row{ID:int64(i+1),CreatedAt:at,SubmitTime:at,UserID:1,Username:"测试用户01",LoginMethod:"password",MjID:fmt.Sprintf("demo-mj-%d",i),TaskID:fmt.Sprintf("demo-task-%d",i),Platform:"demo",Status:"SUCCESS",Action:"generate",IP:"192.0.2.10",RawDetail:map[string]any{"progress":"100%"}}
   if kind=="drawing"{row.SubmitTime*=1000};if e:=row.Normalize(kind,"demo",false);e!=nil{return Manifest{},e};batches[kind]=append(batches[kind],row)
  }
 }
 progress:=map[string]Progress{};for _,k:=range kinds{progress[k]=Progress{AsOf:now,New:Cursor{Stamp:now*specs[k].Scale}}}
 return s.Apply(ctx,batches,progress,now,nil)
}
