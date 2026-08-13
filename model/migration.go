package model

import (
	"errors"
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

// FrtWeekIndexName 由周起始日（YYYY-MM-DD）推导分周索引名。
// 必须去掉连字符：PG 未加引号的标识符不允许 '-'，否则 CREATE INDEX 直接语法报错。
// 状态检查与索引创建共用此函数，避免两处各自拼接导致名称对不上。
func FrtWeekIndexName(weekStart string) string {
	return fmt.Sprintf("idx_logs_frt_w%s", strings.ReplaceAll(weekStart, "-", ""))
}

// ErrFrtMigrationUnsupported 表示当前日志库不支持分周迁移。
// 本迁移全程依赖 PG 专属语法（date_trunc/FILTER/CONCURRENTLY/::date 转换），
// 在 MySQL、SQLite、ClickHouse 上无等价写法，故在入口直接拒绝而非产出错误 SQL。
var ErrFrtMigrationUnsupported = errors.New("FRT 分周迁移仅支持 PostgreSQL 日志库")

func ensureFrtMigrationSupported() error {
	if !common.UsingLogDatabase(common.DatabaseTypePostgreSQL) {
		return ErrFrtMigrationUnsupported
	}
	return nil
}

func GetFrtMigrationWeeks() ([]MigrationWeek, error) {
	if err := ensureFrtMigrationSupported(); err != nil {
		return nil, err
	}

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
			indexExists, err := checkIndexExists(FrtWeekIndexName(weekStartStr))
			if err != nil {
				return nil, err
			}

			if indexExists {
				status, err = weekBackfillStatus(weekStartStr)
				if err != nil {
					return nil, err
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

// weekBackfillStatus 判定某周两个物化列的整体回填进度。
//
// frt_ms 与 stream_error 由同一次周迁移一起回填，任一列未填满该周就不算完成，
// 否则前端会把只回填了一半的周显示为 completed，运维据此跳过、留下统计漏数。
// 两列的「已填」口径不同：frt_ms 只在 frt > 0 时落值（断流哨兵与缺失均为 NULL），
// stream_error 只在 other 带 stream_status 时落值，故都以「该列还有多少行可填但未填」
// 而非「NULL 行数」来判断——用 NULL 行数会让永远填不满的周卡在 partial。
func weekBackfillStatus(weekStart string) (string, error) {
	checkQuery := `
		SELECT
			COUNT(*) FILTER (
				WHERE frt_ms IS NULL
					AND other != '' AND other != '{}'
					AND CAST(other::json->>'frt' AS DOUBLE PRECISION) > 0
			) AS frt_pending,
			COUNT(*) FILTER (
				WHERE stream_error IS NULL
					AND other != '' AND other != '{}'
					AND other::json->'stream_status'->>'status' IS NOT NULL
			) AS stream_error_pending,
			COUNT(*) FILTER (WHERE frt_ms IS NOT NULL OR stream_error IS NOT NULL) AS filled_count
		FROM logs
		WHERE is_stream = true
			AND type = 2
			AND created_at >= extract(epoch from ?::timestamp)
			AND created_at < extract(epoch from (?::timestamp + INTERVAL '7 days'))
	`
	var result struct {
		FrtPending         int64 `gorm:"column:frt_pending"`
		StreamErrorPending int64 `gorm:"column:stream_error_pending"`
		FilledCount        int64 `gorm:"column:filled_count"`
	}
	if err := LOG_DB.Raw(checkQuery, weekStart, weekStart).Scan(&result).Error; err != nil {
		return "", err
	}

	if result.FrtPending == 0 && result.StreamErrorPending == 0 {
		return "completed", nil
	}
	if result.FilledCount > 0 {
		return "partial", nil
	}
	return "pending", nil
}

func checkIndexExists(indexName string) (bool, error) {
	var count int64
	query := `
		SELECT COUNT(*)
		FROM pg_indexes
		WHERE indexname = ?
	`
	// GORM 的 Raw(...).Count(&count) 不会执行原始 SQL，必须用 Scan 落值。
	if err := LOG_DB.Raw(query, indexName).Scan(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func EnsureFrtMsColumn() error {
	return ensureLogColumn("frt_ms", "DOUBLE PRECISION")
}

// EnsureStreamErrorColumn 补齐流异常物化列。
//
// 与 frt_ms 同为统计路径的唯一取值来源（见 model/log.go 的 streamErrorCond），
// 列缺失时回填与统计都会直接报错，故迁移任务每周执行前先补列。
func EnsureStreamErrorColumn() error {
	return ensureLogColumn("stream_error", "BOOLEAN")
}

// ensureLogColumn 幂等地为 logs 表补一列，已存在则跳过。
//
// columnName 与 columnType 均来自调用方的编译期常量，不接受外部输入，
// 故可安全拼进 ALTER TABLE（PG 的 DDL 不支持参数绑定标识符与类型）。
func ensureLogColumn(columnName, columnType string) error {
	if err := ensureFrtMigrationSupported(); err != nil {
		return err
	}

	var count int64
	query := `
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_name = 'logs' AND column_name = ?
	`
	// GORM 的 Raw(...).Count(&count) 不会执行原始 SQL，必须用 Scan 落值。
	if err := LOG_DB.Raw(query, columnName).Scan(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil // 列已存在
	}

	return LOG_DB.Exec(fmt.Sprintf("ALTER TABLE logs ADD COLUMN %s %s", columnName, columnType)).Error
}

func GetWeekRange(weekNo int) (*MigrationWeek, error) {
	if err := ensureFrtMigrationSupported(); err != nil {
		return nil, err
	}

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

	// Scan 无匹配行时不报错、wd 保持零值，此时 WeekStart 会退化成 0001-01-01，
	// 拿它去回填和建索引会污染数据，故显式拒绝越界周号。
	if wd.WeekNo == 0 || wd.WeekStart.IsZero() {
		return nil, fmt.Errorf("周号 %d 不存在", weekNo)
	}

	return &MigrationWeek{
		WeekNo:      wd.WeekNo,
		WeekStart:   wd.WeekStart.Format("2006-01-02"),
		WeekEnd:     wd.WeekEnd.Format("2006-01-02"),
		RecordCount: wd.RecordCount,
	}, nil
}

func BackfillFrtMsForWeek(weekStart, weekEnd string) error {
	if err := ensureFrtMigrationSupported(); err != nil {
		return err
	}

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

// BackfillStreamErrorForWeek 回填一周内消费型流式日志的 stream_error 物化列。
//
// 取值口径必须与 StreamErrorFromOther 完全一致，否则回填后的历史数据与新写入数据
// 统计口径不同：Other.stream_status.status = 'error' 判为 true，'ok' 判为 false，
// 缺少 stream_status 的行保持 NULL（无流状态可判定，不参与流异常统计）。
//
// 幂等：只更新 stream_error IS NULL 的行，重复执行不会改写已回填结果，
// 也不会覆盖新写入路径落库的值。
func BackfillStreamErrorForWeek(weekStart, weekEnd string) error {
	if err := ensureFrtMigrationSupported(); err != nil {
		return err
	}

	// other::json->'stream_status'->>'status' 对应 StreamErrorFromOther 里的
	// parsed["stream_status"]["status"]；该键不存在时 PG 返回 NULL，CASE 落到 ELSE NULL，
	// 与 Go 侧返回 nil 一致。
	updateSQL := `
		UPDATE logs
		SET stream_error = CASE
			WHEN other != '' AND other != '{}'
				AND other::json->'stream_status'->>'status' = 'error'
			THEN true
			WHEN other != '' AND other != '{}'
				AND other::json->'stream_status'->>'status' IS NOT NULL
			THEN false
			ELSE NULL
		END
		WHERE is_stream = true
			AND type = 2
			AND stream_error IS NULL
			AND created_at >= extract(epoch from ?::timestamp)
			AND created_at < extract(epoch from (?::timestamp + INTERVAL '7 days'))
	`
	return LOG_DB.Exec(updateSQL, weekStart, weekStart).Error
}

// CreateStreamErrorIndex 建立流异常统计所需的部分索引。
//
// 索引只覆盖 stream_error = true 的行（全量约占流式日志的 1%），
// 使 count(*) 走 Index Only Scan 而不必读取 7 GB 主表；
// created_at 作为前导列支撑统计接口固定携带的时间范围过滤。
func CreateStreamErrorIndex() error {
	if err := ensureFrtMigrationSupported(); err != nil {
		return err
	}

	const indexName = "idx_logs_stream_error_created"
	exists, err := checkIndexExists(indexName)
	if err != nil {
		return err
	}
	if exists {
		common.SysLog(fmt.Sprintf("索引 %s 已存在，跳过创建", indexName))
		return nil
	}

	// CONCURRENTLY 避免锁表阻塞线上写入；索引名为编译期常量，无注入风险。
	createSQL := fmt.Sprintf(`
		CREATE INDEX CONCURRENTLY %s
		ON logs (created_at)
		WHERE stream_error = true
	`, indexName)
	return LOG_DB.Exec(createSQL).Error
}

func CreateFrtIndexForWeek(indexName, weekStart, weekEnd string) error {
	if err := ensureFrtMigrationSupported(); err != nil {
		return err
	}

	// 校验 weekStart 格式（防注入）：YYYY-MM-DD 共 10 字符，全数字与连字符。
	if len(weekStart) != 10 || weekStart[4] != '-' || weekStart[7] != '-' {
		return fmt.Errorf("weekStart 格式非法: %s", weekStart)
	}
	for i, c := range weekStart {
		if i == 4 || i == 7 {
			continue
		}
		if c < '0' || c > '9' {
			return fmt.Errorf("weekStart 含非数字字符: %s", weekStart)
		}
	}
	// 校验 indexName 格式（防注入）：仅字母、数字、下划线，长度合理。
	// PG 标识符限 63 字节，我们的格式 idx_logs_frt_wYYYYMMDD = 26 字符。
	if len(indexName) == 0 || len(indexName) > 63 {
		return fmt.Errorf("indexName 长度非法: %s", indexName)
	}
	for _, c := range indexName {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return fmt.Errorf("indexName 含非法字符: %s", indexName)
		}
	}

	// 检查索引是否已存在
	exists, err := checkIndexExists(indexName)
	if err != nil {
		return err
	}

	if exists {
		common.SysLog(fmt.Sprintf("索引 %s 已存在，跳过创建", indexName))
		return nil
	}

	// CREATE INDEX CONCURRENTLY 不能用 prepared statement（PG 限制），
	// 但 indexName 和 weekStart 已校验格式，拼接安全。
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
