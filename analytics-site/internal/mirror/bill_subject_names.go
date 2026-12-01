package mirror

import (
	"encoding/csv"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Older jobs do not carry the label captured at preview time. Read a small
// prefix of their own exported detail files; never query the live PG source
// or substitute a current name for a historical name.
func billJobWithSubjectNames(root string, job AnalyticsBillJob) AnalyticsBillJob {
	scope := &job.Scope
	needUser := scope.UserID > 0 && scope.UserName == ""
	needToken := scope.TokenID > 0 && scope.TokenName == ""
	if (!needUser && !needToken) || !validAnalyticsBillID(job.ID) {
		return job
	}
	files, err := os.OpenRoot(root)
	if err != nil {
		return job
	}
	defer files.Close()
	checked := 0
	for i := len(job.Artifacts) - 1; i >= 0 && checked < 3; i-- {
		a := job.Artifacts[i]
		day := strings.TrimSuffix(a.Name, ".csv")
		if a.Kind != "detail" || a.Name != day+".csv" || a.ID != "detail-"+day {
			continue
		}
		if _, e := time.Parse(time.DateOnly, day); e != nil {
			continue
		}
		path := filepath.Join("exports", "bills", job.ID, a.Name)
		if a.Path != filepath.ToSlash(path) {
			continue
		}
		checked++
		user, token := billReadSubjectNames(files, path)
		if needUser && user != "" {
			scope.UserName, needUser = user, false
		}
		if needToken && token != "" {
			scope.TokenName, needToken = token, false
		}
		if !needUser && !needToken {
			break
		}
	}
	return job
}

func billReadSubjectNames(root *os.Root, path string) (user, token string) {
	// Stat first so an unexpected pipe is never opened as a CSV artifact.
	fi, err := root.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return "", ""
	}
	file, err := root.Open(path)
	if err != nil {
		return "", ""
	}
	defer file.Close()
	reader := csv.NewReader(io.LimitReader(file, 256*1024))
	header, err := reader.Read()
	if err != nil || len(header) != len(exportHeader)+1 || header[2] != "用户名" || header[3] != "令牌名称" {
		return "", ""
	}
	for i := 0; i < 16 && (user == "" || token == ""); i++ {
		row, err := reader.Read()
		if err != nil {
			break
		}
		if user == "" && len(row[2]) <= 1024 {
			user = row[2]
		}
		if token == "" && len(row[3]) <= 1024 {
			token = row[3]
		}
	}
	return user, token
}
