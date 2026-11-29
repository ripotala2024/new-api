package mirror

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (s *Server) downloadBillArtifact(w http.ResponseWriter, r *http.Request) {
	job, ok := s.billService.Jobs.Get(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "BILL_NOT_FOUND")
		return
	}
	if !job.PreviewConfirmed {
		fail(w, http.StatusConflict, "BILL_PREVIEW_CONFIRMATION_REQUIRED")
		return
	}
	if job.State != analyticsBillStateSucceeded {
		fail(w, http.StatusConflict, "BILL_NOT_READY")
		return
	}
	artifactID := r.PathValue("artifact")
	var artifact AnalyticsBillArtifact
	for _, candidate := range job.Artifacts {
		if candidate.ID == artifactID {
			artifact = candidate
			break
		}
	}
	if artifact.ID == "" || artifact.Path == "" || artifact.ExpiresAt <= time.Now().Unix() {
		fail(w, http.StatusNotFound, "BILL_ARTIFACT_NOT_FOUND")
		return
	}
	root, err := filepath.Abs(s.store.Root)
	if err != nil {
		fail(w, http.StatusNotFound, "BILL_ARTIFACT_NOT_FOUND")
		return
	}
	relative := filepath.Clean(filepath.FromSlash(artifact.Path))
	if filepath.IsAbs(relative) {
		fail(w, http.StatusNotFound, "BILL_ARTIFACT_NOT_FOUND")
		return
	}
	full := filepath.Join(root, relative)
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		fail(w, http.StatusNotFound, "BILL_ARTIFACT_NOT_FOUND")
		return
	}
	file, err := os.Open(full)
	if err != nil {
		fail(w, http.StatusNotFound, "BILL_ARTIFACT_NOT_FOUND")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || artifact.Bytes != info.Size() {
		fail(w, http.StatusNotFound, "BILL_ARTIFACT_NOT_FOUND")
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote(artifact.Name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
 if artifact.Kind=="excel"{w.Header().Set("Content-Type","application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")}
	http.ServeContent(w, r, artifact.Name, info.ModTime(), file)
}
