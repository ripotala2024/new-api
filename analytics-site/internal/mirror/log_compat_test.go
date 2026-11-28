package mirror
import("net/url";"testing";"encoding/json")
func TestLogCompatQueryAndWire(t *testing.T){
 p,e:=parseLogCompat(url.Values{"request_id":{" req "},"p":{"2"},"ps":{"5"},"group":{"g"}})
 if e!=nil||p.Page!=2||p.PageSize!=5||p.RequestID!=" req "||p.Filters["group_name"]!="g"{t.Fatalf("%+v %v",p,e)}
 if _,e=parseLogCompat(url.Values{});e==nil{t.Fatal("unbounded scan accepted")}
 r:=Record{"id":int64(1),"site":"normalized","source_id":int64(1),"legacy_id":" req ","channel_id":int64(3),"group_name":"g","detail":`{"_self_rank_id_kind":"raw","_self_rank_id_raw":" req ","_log_wire_site":"","_log_wire_source_id":0,"cache_tokens":2,"content":"safe"}`}
 row:=legacyLogWire(r)
 if row["request_id"]!=" req "||row["channel"]!=int64(3)||row["group"]!="g"||row["site"]!=""||row["content"]!="safe"{t.Fatalf("%+v",row)}
 if _,ok:=row["source_id"];ok{t.Fatal("local source ID should be omitted")}
 var other map[string]any;if e=json.Unmarshal([]byte(row["other"].(string)),&other);e!=nil||other["cache_tokens"]!=float64(2){t.Fatalf("%v %v",other,e)}
 if _,ok:=other["_self_rank_id_raw"];ok{t.Fatal("internal provenance leaked")}
}
