package mirror
import("encoding/json";"testing")
func TestBenchExactIntegerComparison(t *testing.T){
 if benchValueEqual(json.Number("9007199254740992"),json.Number("9007199254740993")){t.Fatal("unsafe integer rounding")}
 if !benchRecordEqual(Record{"count":int64(7),"rate":0.10000000001},Record{"count":int64(7),"rate":0.1}){t.Fatal("equivalent metrics rejected")}
 if benchRecordEqual(Record{"count":int64(7)},Record{"count":int64(8)}){t.Fatal("count mismatch accepted")}
}
