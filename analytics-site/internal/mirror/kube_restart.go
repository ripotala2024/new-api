package mirror

import (
 "context"
 "net/http"
 "strings"
 "time"
)

// Restart only the exact current Pod, never the StatefulSet or another Pod.
// UID precondition prevents a stale browser or retry deleting its replacement.
func(k *kubeConfigClient) restart(ctx context.Context)error{
 var pod struct{Metadata kubeMeta `json:"metadata"`}
 if e:=k.call(ctx,"GET",k.path("pods",k.pod),"",nil,&pod);e!=nil{return e}
 m:=pod.Metadata
 if m.UID!=k.uid||m.Name!=k.pod||m.Namespace!=k.namespace{return errKubeConflict}
 owned:=false
 for _,o:=range m.Owners{if o.Controller&&o.Kind=="StatefulSet"&&o.Name==strings.TrimSuffix(k.name,"-config"){owned=true}}
 if !owned{return errKubeConflict}
 return k.call(ctx,"DELETE",k.path("pods",k.pod),"application/json",map[string]any{"apiVersion":"v1","kind":"DeleteOptions","preconditions":map[string]string{"uid":k.uid}},nil)
}
func(s *Server) kubeRestart(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"EMBED_READ_ONLY");return}
 if s.kube==nil||s.opt.Runtime==nil{fail(w,409,"K3S_CONFIG_DISABLED");return}
 var req struct{Version string `json:"resource_version"`;Confirm bool `json:"confirm"`}
 if decode(w,r,&req)!=nil||!req.Confirm||req.Version==""{fail(w,400,"CONFIG_CONFIRM_REQUIRED");return}
 // Reject rather than waiting on active HTTP exports, customer requests or
 // other administrators. No new HTTP admission while inspecting workers.
 if !s.kubeRestartMu.TryLock(){fail(w,409,"K3S_RESTART_BUSY");return}
 defer s.kubeRestartMu.Unlock()
 if s.kubeRestarting.Load(){fail(w,409,"K3S_RESTART_PENDING");return}
 c:=s.opt.Runtime;c.mu.Lock();defer c.mu.Unlock()
 m,e:=s.kube.get(r.Context());if e!=nil{runtimeHTTPError(w,e);return}
 if m.Metadata.ResourceVersion!=req.Version{runtimeHTTPError(w,errKubeConflict);return}
 st:=s.syncer.Status()
 if !st.Paused||st.Running||st.PGMaintenanceHold||st.Checkpoint!=nil||s.activationBlocked()||s.backups.status().Active!=nil||s.jobs.Pending()>0||s.selfJobs!=nil&&s.selfJobs.Pending()>0{fail(w,409,"K3S_RESTART_BUSY");return}
 for _,j:=range s.billService.Jobs.List(){if j.State==analyticsBillStatePending||j.State==analyticsBillStateRunning{fail(w,409,"K3S_RESTART_BUSY");return}}
 s.billService.mu.Lock();bills:=len(s.billService.running);s.billService.mu.Unlock()
 if bills>0{fail(w,409,"K3S_RESTART_BUSY");return}
 // Cancel low-priority warming and ensure its engine cleanup completes.
 end:=s.jobs.beginForeground()
 accepted:=false
 defer func(){if !accepted{end()}}()
 ctx,cancel:=context.WithTimeout(r.Context(),5*time.Second);defer cancel()
 if e=s.store.acquire(ctx);e!=nil{fail(w,409,"K3S_RESTART_BUSY");return}
 defer s.store.release()
 if s.selfStore!=nil{if e=s.selfStore.acquire(ctx);e!=nil{fail(w,409,"K3S_RESTART_BUSY");return};defer s.selfStore.release()}
 // Keep the readiness and HTTP fence on success; the StatefulSet controller
 // creates a new Pod with the updated env. No force, no grace override.
 s.kubeRestarting.Store(true)
 if e=s.kube.restart(r.Context());e!=nil{s.kubeRestarting.Store(false);runtimeHTTPError(w,e);return}
 accepted=true
 writeJSON(w,202,map[string]any{"accepted":true,"pod":s.kube.pod,"message":"K3s accepted graceful Pod deletion; reconnect after restart"})
}
