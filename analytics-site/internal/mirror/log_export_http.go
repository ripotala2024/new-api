package mirror

import (
	"errors"
	"net/http"
	"time"
)

func logExportHTTPError(w http.ResponseWriter,e error){
	switch{
	case errors.Is(e,errLogExportBusy):fail(w,409,e.Error())
	case errors.Is(e,errLogExportFull),errors.Is(e,errSpillSpace):fail(w,507,"LOG_EXPORT_STORAGE_LIMIT")
	case errors.Is(e,errLogExportNotFound):fail(w,404,e.Error())
	case errors.Is(e,errLogExportState):fail(w,409,e.Error())
	case errors.Is(e,errLogExportInvalid):fail(w,400,e.Error())
	case errors.Is(e,errLogExportJournal):fail(w,503,e.Error())
	default:fail(w,500,"EXPORT_FAILED")
	}
}
func(s *Server)startLogExport(w http.ResponseWriter,r *http.Request){
	if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
	var body struct{QueryID string `json:"query_id"`}
	if decode(w,r,&body)!=nil||len(body.QueryID)!=32{fail(w,400,"INVALID_LOG_EXPORT");return}
	q,m,e:=s.lookup(body.QueryID)
	if e!=nil{fail(w,409,e.Error());return}
	job,e:=s.logExports.Start(s.jobContext,m,q,s.currency())
	if e!=nil{logExportHTTPError(w,e);return}
	writeJSON(w,202,job)
}
func(s *Server)listLogExports(w http.ResponseWriter,r *http.Request){writeJSON(w,200,s.logExports.List())}
func(s *Server)getLogExport(w http.ResponseWriter,r *http.Request){
	job,ok:=s.logExports.Get(r.PathValue("id"));if !ok{fail(w,404,"LOG_EXPORT_NOT_FOUND");return};writeJSON(w,200,job)
}
func(s *Server)cancelLogExport(w http.ResponseWriter,r *http.Request){
	job,e:=s.logExports.Cancel(r.PathValue("id"));if e!=nil{logExportHTTPError(w,e);return};writeJSON(w,202,job)
}
func(s *Server)deleteLogExport(w http.ResponseWriter,r *http.Request){
	if e:=s.logExports.Delete(r.PathValue("id"));e!=nil{logExportHTTPError(w,e);return}
	writeJSON(w,200,map[string]bool{"deleted":true})
}
func(s *Server)downloadLogExport(w http.ResponseWriter,r *http.Request){
	job,f,e:=s.logExports.Open(r.PathValue("id"));if e!=nil{logExportHTTPError(w,e);return};defer f.Close()
	// The background generation is not an HTTP request. A separately
	// bounded download deadline also permits browser-native Range requests.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2*time.Hour))
	w.Header().Set("Content-Disposition","attachment; filename="+job.Name)
	w.Header().Set("Cache-Control","no-store")
	w.Header().Set("Content-Type","text/csv; charset=utf-8")
	if job.Name=="analytics-logs.zip"{w.Header().Set("Content-Type","application/zip")}
	http.ServeContent(w,r,job.Name,time.Unix(job.UpdatedAt,0),f)
}
