package mirror

import (
 "context"
 "errors"
)

type restoreTailReplay struct{
 Kind string `json:"kind"`
 From int64 `json:"from"`
 PreviouslyScannedUntil int64 `json:"previously_scanned_until"`
 FirstTargetRecordAt int64 `json:"first_target_record_at"`
}
func cursorEarlier(a,b Cursor)bool{return a.Stamp<b.Stamp||a.Stamp==b.Stamp&&a.ID<b.ID}

// Legacy backups may already have advanced past the real source's last
// event before this feature was deployed. Use the earlier of the actual
// local edge record and observed empty tail, never wall-clock scan time.
// Drawing anchors have second precision; use the beginning of that second.
func restoreTailStart(m Manifest,kind string,anchors []restoreAnchor)Cursor{
 p:=m.Progress[kind];scale:=specs[kind].Scale
 start:=Cursor{Stamp:m.CoverageStart*scale}
 var last restoreAnchor
 for _,a:=range anchors{if a.Kind==kind&&(last.ID==0||restoreAnchorBefore(a,last,true)){last=a}}
 if last.ID!=0{
  start=Cursor{Stamp:last.CreatedAt*scale,ID:last.ID}
  if kind=="drawing"{start.ID=0}
 }
 if validEmptyTail(p,scale,m.CoverageStart)&&cursorEarlier(p.EmptyTail,start){start=p.EmptyTail}
 return start
}

// Positive target evidence schedules conservative replay; absence is not
// proof of retention or complete history. No deletion or PG write occurs.
// Normal sync will apply source rows using the existing identity/hash rules.
func probeRestoreTails(ctx context.Context,m Manifest,source bulkSource,anchors []restoreAnchor)(Manifest,[]restoreTailReplay,error){
 next:=m;next.Progress=copyProgress(m.Progress)
 replay:=[]restoreTailReplay{}
 for _,kind:=range kinds{
  if e:=ctx.Err();e!=nil{return m,nil,e}
  p:=next.Progress[kind];scale:=specs[kind].Scale
  if p.New.Stamp<=m.CoverageStart*scale{continue}
  start:=restoreTailStart(m,kind,anchors)
  upper:=p.New.Stamp
  if start.Stamp>=upper{continue}
  page,e:=source.Pull(ctx,kind,"created",start,upper,1);if e!=nil{return m,nil,e}
  if len(page.Rows)==0{
   if !page.Exhausted||page.Next!=(Cursor{Stamp:upper}){return m,nil,errors.New("invalid restore empty-tail probe")}
   if p.New.ID==0{p.EmptyTail=start;next.Progress[kind]=p}
   continue
  }
  if len(page.Rows)!=1||len(page.Positions)!=1||!cursorEarlier(start,page.Positions[0])||page.Positions[0].Stamp>=upper{return m,nil,errors.New("invalid restore tail probe cursor")}
  from:=max(m.CoverageStart,start.Stamp/scale)
  replay=append(replay,restoreTailReplay{kind,from,p.AsOf,page.Positions[0].Stamp/scale})
  p.New=Cursor{Stamp:from*scale};p.AsOf=from
  p.EmptyTail=Cursor{};p.LastCreatedAt=0
  if p.HandoffFrom==0||p.HandoffFrom>from{p.HandoffFrom=from}
  p.History=Cursor{};p.HistoryEnd=0;p.HistoryCheckedAt=0
  next.Progress[kind]=p
  if next.DataAsOf>from{next.DataAsOf=from}
 }
 return next,replay,nil
}
