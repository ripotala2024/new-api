package mirror

import (
 "context"
 "net/http"
 "strings"
 "time"
)

// Query only this Pod using the existing scoped read permission. A recreated
// Pod cannot expose the old UID's lastState, so unknown is not "no OOM".
type podTermination struct{
 Reason string `json:"reason"`
 ExitCode int `json:"exitCode"`
 Signal int `json:"signal"`
 FinishedAt string `json:"finishedAt"`
}
type podRestartDiagnostics struct{
 Known bool `json:"known"`
 Source string `json:"source"`
 Unavailable string `json:"unavailable,omitempty"`
 RestartCount *int `json:"restart_count,omitempty"`
 Reason string `json:"reason,omitempty"`
 ExitCode *int `json:"exit_code,omitempty"`
 Signal *int `json:"signal,omitempty"`
 FinishedAt string `json:"finished_at,omitempty"`
}
func(k *kubeConfigClient) restartDiagnostics(ctx context.Context)podRestartDiagnostics{
 out:=podRestartDiagnostics{Source:"kubernetes_current_pod"}
 if k==nil{out.Unavailable="K3S_POD_STATUS_UNAVAILABLE";return out}
 var pod struct{
  Metadata kubeMeta `json:"metadata"`
  Status struct{
   Containers []struct{
    Name string `json:"name"`
    RestartCount int `json:"restartCount"`
    LastState struct{Terminated *podTermination `json:"terminated"`} `json:"lastState"`
   } `json:"containerStatuses"`
  } `json:"status"`
 }
 if e:=k.call(ctx,"GET",k.path("pods",k.pod),"",nil,&pod);e!=nil{out.Unavailable=e.Error();return out}
 if pod.Metadata.UID!=k.uid||pod.Metadata.Name!=k.pod||pod.Metadata.Namespace!=k.namespace{out.Unavailable="K3S_POD_IDENTITY_CHANGED";return out}
 owned:=false
 for _,o:=range pod.Metadata.Owners{if o.Controller&&o.Kind=="StatefulSet"&&o.Name==strings.TrimSuffix(k.name,"-config"){owned=true}}
 if !owned{out.Unavailable="K3S_POD_IDENTITY_CHANGED";return out}
 for _,c:=range pod.Status.Containers{
  if c.Name!="analytics"{continue}
  out.RestartCount=&c.RestartCount
  if t:=c.LastState.Terminated;t!=nil{
   out.Known=true;out.Reason=t.Reason;out.ExitCode=&t.ExitCode;out.Signal=&t.Signal;out.FinishedAt=t.FinishedAt
   return out
  }
 }
 out.Unavailable="K3S_PREVIOUS_TERMINATION_UNKNOWN"
 return out
}
func(s *Server) resourceRestartStatus(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r){fail(w,403,"EMBED_READ_ONLY");return}
 ctx,cancel:=context.WithTimeout(r.Context(),3*time.Second);defer cancel()
 writeJSON(w,200,s.kube.restartDiagnostics(ctx))
}
