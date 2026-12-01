package mirror
import "testing"

func TestEmptyTailSurvivesRepeatedEmptyScans(t *testing.T){
 p:=Progress{New:Cursor{Stamp:100}}
 p=observeCreatedPage(p,Page{Rows:[]Row{{ID:7}},Positions:[]Cursor{{Stamp:120,ID:7}},Next:Cursor{Stamp:200},Exhausted:true},1)
 p.New=Cursor{Stamp:200}
 if p.LastCreatedAt!=120||p.EmptyTail!=(Cursor{Stamp:120,ID:7}){t.Fatalf("first tail %+v",p)}
 for _,end:=range []int64{300,400,500}{
  p=observeCreatedPage(p,Page{Next:Cursor{Stamp:end},Exhausted:true},1);p.New=Cursor{Stamp:end}
  if p.LastCreatedAt!=120||p.EmptyTail!=(Cursor{Stamp:120,ID:7}){t.Fatalf("lost tail %+v",p)}
 }
 p=observeCreatedPage(p,Page{Rows:[]Row{{ID:8}},Positions:[]Cursor{{Stamp:510,ID:8}},Next:Cursor{Stamp:510,ID:8}},1)
 if p.LastCreatedAt!=510||p.EmptyTail!=(Cursor{}){t.Fatalf("nonexhausted page %+v",p)}
}
func TestEmptyTailNativeDrawingCursor(t *testing.T){
 p:=Progress{New:Cursor{Stamp:100000}}
 p=observeCreatedPage(p,Page{Rows:[]Row{{ID:1}},Positions:[]Cursor{{Stamp:123456,ID:1}},Next:Cursor{Stamp:200000},Exhausted:true},1000)
 if p.LastCreatedAt!=123||p.EmptyTail!=(Cursor{Stamp:123456,ID:1}){t.Fatalf("%+v",p)}
}
