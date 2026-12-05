package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	errAnalyticsBillFuturePeriod         = errors.New("bill period starts in the future")
	errAnalyticsBillConfirmationRequired = errors.New("bill period is incomplete for the selected snapshot")
	errAnalyticsBillPreflightStale       = errors.New("bill preflight is stale")
)

type analyticsBillHTTPRequest struct {
	SnapshotID string `json:"snapshot_id"`
	ScopeHash  string `json:"scope_hash,omitempty"`
 PreviewJobID string `json:"preview_job_id,omitempty"`
	StartDate  string `json:"start_date"`
	EndDate    string `json:"end_date"`
	UserID     int64  `json:"user_id,omitempty"`
	TokenID    int64  `json:"token_id,omitempty"`
	ChannelID  int64  `json:"channel_id,omitempty"`
	Group      string `json:"group,omitempty"`
	Confirm    bool   `json:"confirm,omitempty"`
	PreviewConfirmed bool `json:"preview_confirmed,omitempty"`
}

func (s *Server) analyticsBillScope(body analyticsBillHTTPRequest) (AnalyticsBillScope, Manifest, error) {
	snapshotID := strings.TrimSpace(body.SnapshotID)
	manifest := s.store.Current()
	if snapshotID != "" && snapshotID != "latest" {
		var err error
		manifest, err = s.store.Version(snapshotID)
		if err != nil {
			return AnalyticsBillScope{}, Manifest{}, err
		}
	}
	return AnalyticsBillScope{
		SnapshotID: manifest.ID,
		StartDate:  strings.TrimSpace(body.StartDate),
		EndDate:    strings.TrimSpace(body.EndDate),
		UserID:     body.UserID,
		TokenID:    body.TokenID,
		ChannelID:  body.ChannelID,
		Group:      strings.TrimSpace(body.Group),
		Currency:   s.currency(),
	}, manifest, nil
}

func (s *Server) billPreflightForScope(ctx context.Context, scope AnalyticsBillScope, manifest Manifest) (AnalyticsBillPreflight, error) {
	preflightCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return s.store.BillPreflight(preflightCtx, manifest, scope, time.Now())
}

func validateAnalyticsBillConfirmation(scope AnalyticsBillScope, preflight AnalyticsBillPreflight, confirmed bool) error {
	start, _, err := analyticsBillDateRange(scope.StartDate, scope.EndDate)
	if err != nil {
		return err
	}
	if start > time.Now().In(tz).Unix() {
		return errAnalyticsBillFuturePeriod
	}
	if preflight.Incomplete && !confirmed {
		return errAnalyticsBillConfirmationRequired
	}
	return nil
}

func writeAnalyticsBillError(w http.ResponseWriter, err error, preflight *AnalyticsBillPreflight) {
	switch {
	case errors.Is(err, ErrAnalyticsBillPreviewConfirmationRequired):
		fail(w, http.StatusConflict, "BILL_PREVIEW_CONFIRMATION_REQUIRED")
	case errors.Is(err, ErrAnalyticsBillSubjectRequired):
		fail(w, http.StatusBadRequest, "BILL_SUBJECT_REQUIRED")
	case errors.Is(err, ErrAnalyticsBillInvalid):
		fail(w, http.StatusBadRequest, "INVALID_BILL")
	case errors.Is(err, ErrAnalyticsBillBusy):
		fail(w, http.StatusConflict, "BILL_BUSY")
	case errors.Is(err, ErrAnalyticsBillNotFound):
		fail(w, http.StatusNotFound, "BILL_NOT_FOUND")
	case errors.Is(err, errAnalyticsBillFuturePeriod):
		fail(w, http.StatusConflict, "BILL_FUTURE_PERIOD")
	case errors.Is(err, errAnalyticsBillPreflightStale):
		fail(w, http.StatusConflict, "BILL_PREFLIGHT_STALE")
	case errors.Is(err, errAnalyticsBillConfirmationRequired), errors.Is(err, ErrAnalyticsBillIncomplete), errors.Is(err, errAnalyticsBillPreflightStale):
		if preflight != nil {
			code := "BILL_CONFIRMATION_REQUIRED"
			if errors.Is(err, errAnalyticsBillPreflightStale) {
				code = "BILL_PREFLIGHT_STALE"
			}
			writeJSON(w, http.StatusConflict, map[string]any{"error": code, "preflight": preflight})
		} else {
			fail(w, http.StatusConflict, "BILL_CONFIRMATION_REQUIRED")
		}
	default:
		fail(w, http.StatusServiceUnavailable, "BILL_UNAVAILABLE")
	}
}

func (s *Server) createBill(w http.ResponseWriter, r *http.Request) {
 if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
	var body analyticsBillHTTPRequest
	if decode(w, r, &body) != nil {
		fail(w, http.StatusBadRequest, "INVALID_BILL")
		return
	}
	scope, manifest, err := s.analyticsBillScope(body)
	if err != nil {
		fail(w, http.StatusConflict, "SNAPSHOT_EXPIRED")
		return
	}
	// Hash only the business conditions captured by the preview. Confirmation
	// flags control execution and are applied after the canonical scope is saved.
	if err = validateAnalyticsBillScope(scope); err != nil {
		writeAnalyticsBillError(w, err, nil)
		return
	}
	businessScope := scope
	scope.AllowIncomplete = body.Confirm
	scope.PreviewConfirmed = body.PreviewConfirmed
	if !body.PreviewConfirmed {
		writeAnalyticsBillError(w, ErrAnalyticsBillPreviewConfirmationRequired, nil)
		return
	}
	var preflight AnalyticsBillPreflight
 if body.PreviewJobID!=""{
  preview,ok:=s.jobs.Get(body.PreviewJobID,true)
  expected,e:=analyticsBillScopeHash(businessScope)
  if e!=nil||!ok||preview.Operation!="bill-preview"||preview.State!="success"||preview.SnapshotID!=scope.SnapshotID||
   json.Unmarshal(preview.Result,&preflight)!=nil||preflight.ScopeHash!=expected||body.ScopeHash!=expected||preflight.SnapshotID!=scope.SnapshotID||!body.PreviewConfirmed{
   writeAnalyticsBillError(w,errAnalyticsBillPreflightStale,nil);return
  }
 }else{
  // Legacy callers retain the preflight contract. The Portal always
  // submits a completed preview job and does not rescan on confirmation.
  preflight,err=s.billPreflightForScope(r.Context(),scope,manifest)
  if err!=nil{writeAnalyticsBillError(w,err,nil);return}
 }
	if err := validateAnalyticsBillConfirmation(scope, preflight, body.Confirm); err != nil {
		writeAnalyticsBillError(w, err, &preflight)
		return
	}
	if body.Confirm && (strings.TrimSpace(body.ScopeHash) == "" || body.ScopeHash != preflight.ScopeHash) {
		writeAnalyticsBillError(w, errAnalyticsBillPreflightStale, &preflight)
		return
	}
 if manifest.Bulk!=nil{writeAnalyticsBillError(w,ErrAnalyticsBillUnavailable,nil);return}
	scope.UserName, scope.TokenName = preflight.UserName, preflight.TokenName
	job, reused, err := s.billService.CreateOrReusePinned(scope,manifest)
	if err != nil {
		writeAnalyticsBillError(w, err, nil)
		return
	}
	if job.State == analyticsBillStatePending {
		if err := s.billService.Start(r.Context(), job.ID); err != nil {
			writeAnalyticsBillError(w, err, nil)
			return
		}
		job, _ = s.billService.Jobs.Get(job.ID)
	}
	status := http.StatusAccepted
	if reused {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"job": billJobWithSubjectNames(s.store.Root, job), "preflight": preflight, "reused": reused})
}

func (s *Server) listBills(w http.ResponseWriter, r *http.Request) {
    jobs := s.billService.Jobs.List()
    for i := range jobs { jobs[i] = billJobWithSubjectNames(s.store.Root, jobs[i]) }
    writeJSON(w, http.StatusOK, jobs)
}

func (s *Server) getBill(w http.ResponseWriter, r *http.Request) {
	job, ok := s.billService.Jobs.Get(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "BILL_NOT_FOUND")
		return
	}
	writeJSON(w, http.StatusOK, billJobWithSubjectNames(s.store.Root, job))
}

func (s *Server) cancelBill(w http.ResponseWriter, r *http.Request) {
	if err := s.billService.Cancel(r.PathValue("id")); err != nil {
		writeAnalyticsBillError(w, err, nil)
		return
	}
	job, _ := s.billService.Jobs.Get(r.PathValue("id"))
	writeJSON(w, http.StatusOK, billJobWithSubjectNames(s.store.Root, job))
}


// Standalone administrator only; embeddedRouteAllowed intentionally does
// not whitelist this mutation. No preflight or source query is repeated.
func(s *Server) recoverBillPublication(w http.ResponseWriter,r *http.Request){
 id:=r.PathValue("id")
 if err:=s.billService.RecoverPublication(id);err!=nil{
  writeAnalyticsBillError(w,err,nil)
  return
 }
 job,_:=s.billService.Jobs.Get(id)
 writeJSON(w,http.StatusAccepted,billJobWithSubjectNames(s.store.Root,job))
}

func (s *Server) voidBill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.billService.Jobs.Void(id); err != nil {
		writeAnalyticsBillError(w, err, nil)
		return
	}
	job, _ := s.billService.Jobs.Get(id)
	writeJSON(w, http.StatusOK, billJobWithSubjectNames(s.store.Root, job))
}

func (s *Server) deleteBill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.billService.Jobs.Delete(id); err != nil {
		writeAnalyticsBillError(w, err, nil)
		return
	}
	_ = os.RemoveAll(filepath.Join(s.store.Root, "exports", "bills", id))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}


func(s *Server) startBillPreview(w http.ResponseWriter,r *http.Request){
 if !s.authenticated(r)&&!s.embeddedAuthenticated(r){fail(w,403,"LOGIN_REQUIRED");return}
 var body analyticsBillHTTPRequest
 if decode(w,r,&body)!=nil{fail(w,400,"INVALID_BILL");return}
 scope,m,e:=s.analyticsBillScope(body)
 if e!=nil{fail(w,409,"SNAPSHOT_EXPIRED");return}
 if m.Bulk!=nil||m.ID==""{fail(w,409,"SNAPSHOT_NOT_READY");return}
 if e=validateAnalyticsBillScope(scope);e!=nil{writeAnalyticsBillError(w,e,nil);return}
 start,_,_:=analyticsBillDateRange(scope.StartDate,scope.EndDate)
 if start>time.Now().Unix(){writeAnalyticsBillError(w,errAnalyticsBillFuturePeriod,nil);return}
 hash,e:=analyticsBillScopeHash(scope);if e!=nil{writeAnalyticsBillError(w,e,nil);return}
 job,e:=s.jobs.StartWaiting(s.jobContext,"bill-preview:"+hash,"bill-preview",m.ID,5*time.Minute,func(ctx context.Context)(json.RawMessage,error){
  result,e:=s.store.BillPreflight(ctx,m,scope,time.Now())
  if e!=nil{return nil,e}
  return json.Marshal(result)
 })
 if e!=nil{fail(w,429,"BILL_BUSY");return}
 writeJSON(w,202,job)
}
