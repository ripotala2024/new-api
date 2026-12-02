package authz

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/jobs"
)

type AuditEntry struct {
	TS         int64
	Username   string
	RealName   string
	FeatureID  string
	Method     string
	Path       string
	Station    string
	StatusCode int
	Detail     string // 可选：操作详情 JSON（如额度调整的金额、前后余额等）
}

type AuditFilter struct {
	Username  string
	FeatureID string
	SinceTS   int64
	Limit     int
	Offset    int
}

func (s *Store) WriteAudit(e AuditEntry) error {
	_, err := s.db.Exec(
		`INSERT INTO ops_audit(ts, username, feature_id, method, path, station, status_code, detail)
		 VALUES(?,?,?,?,?,?,?,?)`,
		e.TS, e.Username, e.FeatureID, e.Method, e.Path, e.Station, e.StatusCode, e.Detail)
	return err
}

func (s *Store) ListAudit(f AuditFilter) ([]AuditEntry, error) {
	q := `SELECT a.ts, a.username, COALESCE(u.real_name, ''), a.feature_id, a.method, a.path, a.station, a.status_code, a.detail
	      FROM ops_audit a LEFT JOIN ops_user u ON u.username = a.username`
	var conds []string
	var args []any
	if f.Username != "" {
		conds = append(conds, "a.username = ?")
		args = append(args, f.Username)
	}
	if f.FeatureID != "" {
		conds = append(conds, "a.feature_id = ?")
		args = append(args, f.FeatureID)
	}
	if f.SinceTS > 0 {
		conds = append(conds, "a.ts >= ?")
		args = append(args, f.SinceTS)
	}
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY a.ts DESC, a.id DESC"
	if f.Limit > 0 {
		q += " LIMIT ? OFFSET ?"
		args = append(args, f.Limit, f.Offset)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var fid, station string
		var detail sql.NullString
		if err := rows.Scan(&e.TS, &e.Username, &e.RealName, &fid, &e.Method, &e.Path, &station, &e.StatusCode, &detail); err != nil {
			return nil, err
		}
		e.FeatureID, e.Station = fid, station
		if detail.Valid {
			e.Detail = detail.String
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) PurgeAuditBefore(ts int64) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM ops_audit WHERE ts < ?`, ts)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// AuditCleanupJob 返回每 24h 清理超过 retention 的审计记录的 job。
func (s *Store) AuditCleanupJob(retention time.Duration) jobs.Job {
	return jobs.Job{
		Name:     "authz-audit-cleanup",
		Interval: 24 * time.Hour,
		Run: func(_ context.Context) error {
			_, err := s.PurgeAuditBefore(time.Now().Add(-retention).Unix())
			return err
		},
	}
}
