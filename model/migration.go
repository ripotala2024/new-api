package model

import (
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

type MigrationWeek struct {
	WeekNo      int    `json:"weekNo"`
	WeekStart   string `json:"weekStart"`
	WeekEnd     string `json:"weekEnd"`
	RecordCount int64  `json:"recordCount"`
	Status      string `json:"status"`
}

func GetFrtMigrationWeeks() ([]MigrationWeek, error) {
	var weeks []MigrationWeek

	// 查询所有周的数据
	query := `
		WITH week_data AS (
			SELECT
				date_trunc('week', to_timestamp(created_at))::date AS week_start,
				COUNT(*) AS record_count
			FROM logs
			WHERE is_stream = true AND type = 2
			GROUP BY week_start
			ORDER BY week_start
		)
		SELECT
			ROW_NUMBER() OVER (ORDER BY week_start) AS week_no,
			week_start,
			(week_start + INTERVAL '6 days')::date AS week_end,
			record_count
		FROM week_data
	`

	type WeekData struct {
		WeekNo      int
		WeekStart   time.Time
		WeekEnd     time.Time
		RecordCount int64
	}

	var weekDataList []WeekData
	if err := LOG_DB.Raw(query).Scan(&weekDataList).Error; err != nil {
		return nil, err
	}

	// 检查每周的状态
	for _, wd := range weekDataList {
		weekStartStr := wd.WeekStart.Format("2006-01-02")
		weekEndStr := wd.WeekEnd.Format("2006-01-02")

		status := "pending"

		// 检查是否有数据
		if wd.RecordCount == 0 {
			status = "no_data"
		} else {
			// 检查索引是否存在
			indexName := fmt.Sprintf("idx_logs_frt_w%s", strings.ReplaceAll(weekStartStr, "-", ""))
			indexExists, err := checkIndexExists(indexName)
			if err != nil {
				return nil, err
			}

			if indexExists {
				// 检查数据回填情况
				var filledCount, totalCount int64
				checkQuery := `
					SELECT
						COUNT(*) FILTER (WHERE frt_ms IS NOT NULL) AS filled_count,
						COUNT(*) AS total_count
					FROM logs
					WHERE is_stream = true
						AND type = 2
						AND created_at >= extract(epoch from ?::timestamp)
						AND created_at < extract(epoch from (?::timestamp + INTERVAL '7 days'))
				`
				var result struct {
					FilledCount int64 `gorm:"column:filled_count"`
					TotalCount  int64 `gorm:"column:total_count"`
				}

				if err := LOG_DB.Raw(checkQuery, weekStartStr, weekStartStr).Scan(&result).Error; err != nil {
					return nil, err
				}

				filledCount = result.FilledCount
				totalCount = result.TotalCount

				if filledCount == totalCount && totalCount > 0 {
					status = "completed"
				} else if filledCount > 0 {
					status = "partial"
				} else {
					status = "pending"
				}
			}
		}

		weeks = append(weeks, MigrationWeek{
			WeekNo:      wd.WeekNo,
			WeekStart:   weekStartStr,
			WeekEnd:     weekEndStr,
			RecordCount: wd.RecordCount,
			Status:      status,
		})
	}

	return weeks, nil
}

func checkIndexExists(indexName string) (bool, error) {
	var count int64
	query := `
		SELECT COUNT(*)
		FROM pg_indexes
		WHERE indexname = ?
	`
	if err := LOG_DB.Raw(query, indexName).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func EnsureFrtMsColumn() error {
	// 检查列是否存在
	var count int64
	query := `
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_name = 'logs' AND column_name = 'frt_ms'
	`
	if err := LOG_DB.Raw(query).Count(&count).Error; err != nil {
		return err
	}

	if count > 0 {
		return nil // 列已存在
	}

	// 添加列
	alterSQL := `
		ALTER TABLE logs ADD COLUMN frt_ms DOUBLE PRECISION
	`
	return LOG_DB.Exec(alterSQL).Error
}

func GetWeekRange(weekNo int) (*MigrationWeek, error) {
	query := `
		WITH week_data AS (
			SELECT
				date_trunc('week', to_timestamp(created_at))::date AS week_start,
				COUNT(*) AS record_count
			FROM logs
			WHERE is_stream = true AND type = 2
			GROUP BY week_start
			ORDER BY week_start
		),
		numbered_weeks AS (
			SELECT
				ROW_NUMBER() OVER (ORDER BY week_start) AS week_no,
				week_start,
				(week_start + INTERVAL '6 days')::date AS week_end,
				record_count
			FROM week_data
		)
		SELECT week_no, week_start, week_end, record_count
		FROM numbered_weeks
		WHERE week_no = ?
	`

	type WeekData struct {
		WeekNo      int
		WeekStart   time.Time
		WeekEnd     time.Time
		RecordCount int64
	}

	var wd WeekData
	if err := LOG_DB.Raw(query, weekNo).Scan(&wd).Error; err != nil {
		return nil, err
	}

	return &MigrationWeek{
		WeekNo:      wd.WeekNo,
		WeekStart:   wd.WeekStart.Format("2006-01-02"),
		WeekEnd:     wd.WeekEnd.Format("2006-01-02"),
		RecordCount: wd.RecordCount,
	}, nil
}

func BackfillFrtMsForWeek(weekStart, weekEnd string) error {
	updateSQL := `
		UPDATE logs
		SET frt_ms = CASE
			WHEN other != '' AND other != '{}'
			THEN CAST(other::json->>'frt' AS DOUBLE PRECISION)
			ELSE NULL
		END
		WHERE is_stream = true
			AND type = 2
			AND frt_ms IS NULL
			AND created_at >= extract(epoch from ?::timestamp)
			AND created_at < extract(epoch from (?::timestamp + INTERVAL '7 days'))
	`
	return LOG_DB.Exec(updateSQL, weekStart, weekStart).Error
}

func CreateFrtIndexForWeek(indexName, weekStart, weekEnd string) error {
	// 检查索引是否已存在
	exists, err := checkIndexExists(indexName)
	if err != nil {
		return err
	}

	if exists {
		common.SysLog(fmt.Sprintf("索引 %s 已存在，跳过创建", indexName))
		return nil
	}

	// 创建索引
	createSQL := fmt.Sprintf(`
		CREATE INDEX CONCURRENTLY %s
		ON logs (created_at, type, is_stream, frt_ms)
		WHERE is_stream = true
			AND type = 2
			AND created_at >= extract(epoch from '%s'::timestamp)
			AND created_at < extract(epoch from ('%s'::timestamp + INTERVAL '7 days'))
	`, indexName, weekStart, weekStart)

	return LOG_DB.Exec(createSQL).Error
}
