package mirror

// Observe only the created-time stream. Correction/history pulls can repeat
// old records and cannot establish that new business data has arrived.
func observeCreatedPage(p Progress,page Page,scale int64)Progress{
 if len(page.Rows)>0{
  p.EmptyTail=Cursor{}
  if len(page.Positions)==len(page.Rows){
   last:=page.Positions[len(page.Positions)-1]
   p.LastCreatedAt=max(p.LastCreatedAt,last.Stamp/scale)
   if page.Exhausted&&last.Stamp<page.Next.Stamp{p.EmptyTail=last}
  }
 }else if page.Exhausted&&page.Next.Stamp>p.New.Stamp{
  if p.EmptyTail.Stamp<=0||p.EmptyTail.Stamp>p.New.Stamp||p.EmptyTail.ID<0{p.EmptyTail=p.New}
 }
 return p
}
type emptyTailInfo struct{
 Kind string `json:"kind"`
 LastCreatedAt int64 `json:"last_created_at,omitempty"`
 EmptyFrom int64 `json:"empty_from"`
 ScannedUntil int64 `json:"scanned_until"`
}
func validEmptyTail(p Progress,scale,coverage int64)bool{
 return p.EmptyTail.Stamp>0&&p.EmptyTail.ID>=0&&p.EmptyTail.Stamp>=coverage*scale&&p.EmptyTail.Stamp<p.New.Stamp&&p.New.ID==0
}
func emptyTailSummary(m Manifest)[]emptyTailInfo{
 out:=[]emptyTailInfo{}
 for _,kind:=range kinds{
  p:=m.Progress[kind];scale:=specs[kind].Scale
  if validEmptyTail(p,scale,m.CoverageStart){out=append(out,emptyTailInfo{kind,p.LastCreatedAt,p.EmptyTail.Stamp/scale,p.New.Stamp/scale})}
 }
 return out
}
