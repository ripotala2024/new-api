package mirror

import (
 "bytes"
 "encoding/json"
 "errors"
 "strconv"
 "strings"
)

const maxJSInteger int64=9007199254740991
const maxCacheResultBytes=2*1024*1024

// Ranking SQL returns BIGINT metrics and identities. UseNumber preserves
// their decimal digits even in cache entries produced by the previous
// version. Only unsafe integers change wire type; existing ordinary
// numeric consumers keep their number fields and all floats are untouched.
func rankWireJSON(shape string,b []byte)([]byte,error){
 bundle:=strings.HasPrefix(shape,"rankings:")
 if !bundle&&!strings.HasPrefix(shape,"ranking:"){return b,nil}
 dec:=json.NewDecoder(bytes.NewReader(b));dec.UseNumber()
 var payload map[string]any
 if e:=dec.Decode(&payload);e!=nil{return nil,e}
 if payload==nil{return nil,errors.New("invalid rank payload")}
 fields:=strings.Split(rankIntegers+","+cacheUsageColumns+",user_id,token_id,channel_id",",")
 changed:=false
 protect:=func(row map[string]any,key string){
  num,ok:=row[key].(json.Number);if !ok{return}
  n,e:=num.Int64()
  if e==nil&&(n>maxJSInteger||n< -maxJSInteger){
   row[key]=num.String();changed=true
  }
 }
 page:=func(p map[string]any)error{
  items,ok:=p["items"];if !ok{return errors.New("invalid rank page")}
  if items!=nil{
   rows,ok:=items.([]any);if !ok{return errors.New("invalid rank rows")}
   for _,item:=range rows{
    row,ok:=item.(map[string]any);if !ok||row==nil{return errors.New("invalid rank row")}
    for _,key:=range fields{protect(row,key)}
   }
  }
  protect(p,"total")
  return nil
 }
 if bundle{
  for _,dim:=range dimensions{
   p,ok:=payload[dim].(map[string]any);if !ok{return nil,errors.New("invalid rank bundle")}
   if e:=page(p);e!=nil{return nil,e}
  }
 }else if e:=page(payload);e!=nil{return nil,e}
 if !changed{return b,nil}
 return json.Marshal(payload)
}
func marshalCacheResult(shape string,v any)([]byte,error){
 b,e:=json.Marshal(v);if e!=nil{return nil,e}
 if len(b)>maxCacheResultBytes{return nil,errors.New("result exceeds cache response budget")}
 b,e=rankWireJSON(shape,b);if e!=nil{return nil,e}
 if len(b)>maxCacheResultBytes{return nil,errors.New("result exceeds cache response budget")}
 return b,nil
}

// The browser must not convert an exact token identity back to Number before
// drilling down. Accept both the legacy JSON integer and its decimal string,
// while retaining int64 range checking and the existing query validation.
type rankTokenID int64
func(id *rankTokenID) UnmarshalJSON(b []byte)error{
 raw:=string(b)
 if raw=="null"{return nil}
 if len(b)>0&&b[0]=='"'{
  if e:=json.Unmarshal(b,&raw);e!=nil{return e}
 }
 n,e:=strconv.ParseInt(raw,10,64);if e!=nil{return errors.New("invalid token ID")}
 *id=rankTokenID(n)
 return nil
}
