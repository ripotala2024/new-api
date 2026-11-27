package mirror

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"io"
	"strings"
)

func (s *Store) ExportRank(ctx context.Context, m Manifest, q Query, dim string, w io.Writer, c Currency) error {
	keys, ok := groupKeys[dim]
	if !ok || dim == "token-model" || q.Category != "common" {
		return errors.New("invalid ranking export")
	}
	return s.Read(ctx, func(db *sql.DB) error {
		if e := s.rankingWindow(ctx, db, m, q); e != nil {
			return e
		}
		var n int64
		if e := db.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT "+keys+" FROM ranking_window GROUP BY "+keys+")").Scan(&n); e != nil {
			return e
		}
		if n > 50000 {
			return errors.New("ranking export exceeds 50000 rows")
		}
		rows, e := db.QueryContext(ctx, "SELECT "+keys+","+metricsSQL+" FROM ranking_window GROUP BY "+keys+" ORDER BY quota DESC,"+keys)
		if e != nil {
			return e
		}
		defer rows.Close()
		if _, e = w.Write([]byte{0xef, 0xbb, 0xbf}); e != nil {
			return e
		}
		cw := csv.NewWriter(w)
		columns, e := rows.Columns()
		if e != nil {
			return e
		}
		headers := append([]string(nil), columns...)
		for i, name := range columns {
			if name == "quota" {
				headers[i] = "消耗金额(CNY)"
			}
			if name == "original_quota" {
				headers[i] = "原价金额(CNY)"
			}
		}
		if e = cw.Write(headers); e != nil {
			return e
		}
		for rows.Next() {
			if e = ctx.Err(); e != nil {
				return e
			}
			vals := make([]any, len(columns))
			dest := make([]any, len(columns))
			for i := range vals {
				dest[i] = &vals[i]
			}
			if e = rows.Scan(dest...); e != nil {
				return e
			}
			record := make([]string, len(columns))
			for i, v := range vals {
				record[i] = textValue(v)
				if (columns[i] == "quota" || columns[i] == "original_quota") && v != nil {
					record[i] = c.amount(floatValue(v) / c.QuotaPerUnit)
				}
				if strings.Contains(keys, columns[i]) {
					record[i] = safeCell(record[i])
				}
			}
			if e = cw.Write(record); e != nil {
				return e
			}
		}
		if e = rows.Err(); e != nil {
			return e
		}
		cw.Flush()
		return cw.Error()
	})
}
