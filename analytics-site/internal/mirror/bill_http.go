package mirror

import (
	"context"
	"errors"
	"net/http"\n\t"crypto/subtle"
	"strings"
	"time"
)

var (
	errAnalyticsBillFuturePeriod = errors.New("bill period starts in the future")
	errAnalyticsBillConfirmationRequired = errors.New("bill period is incomplete for the selected snapshot")
	errAnalyticsBillPreflightStale = errors.New("bill preflight is stale")
	errAnalyticsBillPreflightStale = errors.New("bill preflight is stale")
)

type analyticsBillHTTPRequest struct {
	SnapshotID string `json:"snapshot_id"`
	ScopeHash string `json:"scope_hash,omitempty"`
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
	UserID    int64  `json:"user_id,omitempty"`
	TokenID   int64  `json:"token_id,omitempty"`
	Group     string `json:"group,omitempty"`
	Confirm   bool   `json:"confirm,omitempty"`
	ScopeHash string `json:"scope_hash,omitempty"`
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
	var body analyticsBillHTTPRequest
	if decode(w, r, &body) != nil {
		fail(w, http.StatusBadRequest, "INVALID_BILL")
		return
	}
	scope, manifest, err := s.analyticsBillScope(body)
	scope.AllowIncomplete = body.Confirm
	if err != nil {
		fail(w, http.StatusConflict, "SNAPSHOT_EXPIRED")
		return
	}
	preflight, err := s.billPreflightForScope(r.Context(), scope, manifest)
	if err != nil {
		writeAnalyticsBillError(w, err, nil)
		return
	}
	if err := validateAnalyticsBillConfirmation(scope, preflight, body.Confirm); err != nil {
		writeAnalyticsBillError(w, err, &preflight)
		return
	}
	if body.Confirm && (strings.TrimSpace(body.ScopeHash) == "" || body.ScopeHash != preflight.ScopeHash) {
		writeAnalyticsBillError(w, errAnalyticsBillPreflightStale, &preflight)
		return
	}
	job, reused, err := s.billService.CreateOrReuse(scope)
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
	writeJSON(w, status, map[string]any{"job": job, "preflight": preflight, "reused": reused})
}

func (s *Server) listBills(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.billService.Jobs.List())
}

func (s *Server) getBill(w http.ResponseWriter, r *http.Request) {
	job, ok := s.billService.Jobs.Get(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "BILL_NOT_FOUND")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) cancelBill(w http.ResponseWriter, r *http.Request) {
	if err := s.billService.Cancel(r.PathValue("id")); err != nil {
		writeAnalyticsBillError(w, err, nil)
		return
	}
	job, _ := s.billService.Jobs.Get(r.PathValue("id"))
	writeJSON(w, http.StatusOK, job)
}
