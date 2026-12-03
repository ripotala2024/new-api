package latmon

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Store 封装 latmon 本地库读写（配置 + 命中样本 + 延迟事件 + 告警状态 + 游标）。
type Store struct {
	db *sql.DB
}

// NewStore 构造 store。
func NewStore(db *sql.DB) *Store { return &Store{db: db} }

// ApplyMigrations 逐条执行 DDL，容忍 ADD COLUMN 的 duplicate column 幂等错误。
// 生产路径由 localstore.DB 做同样容错；此函数供测试等不经 localstore 的调用方复用同一契约。
func ApplyMigrations(db *sql.DB) error {
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			if isDuplicateColumn(err) {
				continue
			}
			return err
		}
	}
	return nil
}

func isDuplicateColumn(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate column")
}

// --- 配置 ---

// GetConfig 读全局配置（单行 id=1）。空库或零值列一律回落默认值，
// 保证调用方拿到的阈值永远是可用的——threshold_ms=0 会让每条日志都算命中。
func (s *Store) GetConfig(ctx context.Context) (Config, error) {
	var c Config
	err := s.db.QueryRowContext(ctx,
		`SELECT threshold_ms, ratio_pct, window_sec, poll_sec, min_samples, retention_days, updated_at, updated_by
		   FROM lat_config WHERE id=1`).
		Scan(&c.ThresholdMs, &c.RatioPct, &c.WindowSec, &c.PollSec, &c.MinSamples,
			&c.RetentionDays, &c.UpdatedAt, &c.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return DefaultConfig(), err
	}
	return c.withDefaults(), nil
}

// SaveConfig 写全局配置（upsert 到 id=1）。调用方须先过 ValidateConfig。
func (s *Store) SaveConfig(ctx context.Context, c Config, operator string, now int64) error {
	// 旧调用方省略保留期时，保留原配置；首次写入使用 7 天。
	if c.RetentionDays == 0 {
		old, err := s.GetConfig(ctx)
		if err != nil {
			return err
		}
		c.RetentionDays = old.RetentionDays
	}
	if c.RetentionDays < 1 || c.RetentionDays > 365 {
		return fmt.Errorf("保留天数需在 1..365 之间")
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO lat_config(id, threshold_ms, ratio_pct, window_sec, poll_sec,
			min_samples, retention_days, updated_at, updated_by)
		 VALUES (1,?,?,?,?,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET
			threshold_ms=excluded.threshold_ms,
			ratio_pct=excluded.ratio_pct,
			window_sec=excluded.window_sec,
			poll_sec=excluded.poll_sec,
			min_samples=excluded.min_samples,
			retention_days=excluded.retention_days,
			updated_at=excluded.updated_at,
			updated_by=excluded.updated_by`,
		c.ThresholdMs, c.RatioPct, c.WindowSec, c.PollSec, c.MinSamples, c.RetentionDays, now, operator)
	return err
}

// --- 拉取游标 ---

// Cursor 返回某主站已拉取到的日志时间水位；无记录返回 0，
// 由调用方回落到「当前时间往前一个窗口」。
func (s *Store) Cursor(ctx context.Context, stationID string) (int64, error) {
	var ts sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT last_sec FROM lat_cursor WHERE station_id=?`, stationID).Scan(&ts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !ts.Valid {
		return 0, nil
	}
	return ts.Int64, nil
}

// SaveCursor 推进游标。只前进不后退：乱序补拉不该把水位拉回去，
// 否则下一轮会重扫已处理区间（虽有唯一索引兜底，但白跑一遍上游请求）。
func (s *Store) SaveCursor(ctx context.Context, stationID string, sec, now int64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO lat_cursor(station_id, last_sec, updated_at) VALUES (?,?,?)
		 ON CONFLICT(station_id) DO UPDATE SET
			last_sec = MAX(lat_cursor.last_sec, excluded.last_sec),
			updated_at = excluded.updated_at`,
		stationID, sec, now)
	return err
}

// --- 命中样本入库与事件归集 ---

// Breach 是一次越线判定的结果，承载事件建/更新所需的窗口快照。
type Breach struct {
	StationID   string
	ChannelID   int64
	ChannelName string
	ModelName   string
	ThresholdMs int64
	RatioPct    int   // 触发时实际占比
	SampleTotal int64 // 窗口内总有效样本
	SampleHit   int64 // 窗口内命中数
	Samples     []Sample
}

// IngestBreach 在单事务内落一次越线判定：先找/建未处置事件，再把命中样本
// 幂等写入并挂到该事件，最后按实际新增的样本累加统计。返回事件 id 与新增样本数。
//
// 事务包住三步是为了不出现「事件建了但样本没挂上」或「样本入库但计数没加」的
// 半成品状态——那会让页面上的 hit_count 与样本列表长度长期不一致。
func (s *Store) IngestBreach(ctx context.Context, b Breach, now int64) (int64, int, error) {
	if b.StationID == "" {
		return 0, 0, fmt.Errorf("latmon: breach missing station id")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()

	eventID, err := upsertEvent(ctx, tx, b, now)
	if err != nil {
		return 0, 0, err
	}

	inserted := 0
	var (
		streamAdd    int64
		nonStreamAdd int64
		maxLatency   int64
		minCreated   int64
		maxCreated   int64
	)
	for _, sp := range b.Samples {
		res, execErr := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO lat_sample(
				station_id, src_log_id, created_at, ingested_at, username, token_id,
				token_name, model_name, channel_id, channel_name, request_id,
				latency_ms, is_stream, user_group, event_id
			) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			sp.StationID, sp.SrcLogID, sp.CreatedAt, now, sp.Username, sp.TokenID,
			sp.TokenName, sp.ModelName, sp.ChannelID, sp.ChannelName, sp.RequestID,
			sp.LatencyMs, sp.IsStream, sp.Group, eventID)
		if execErr != nil {
			return 0, 0, execErr
		}
		affected, raErr := res.RowsAffected()
		if raErr != nil {
			return 0, 0, raErr
		}
		if affected == 0 {
			// 已存在（窗口重叠重复拉取），不重复计数。
			continue
		}
		inserted++
		if sp.IsStream {
			streamAdd++
		} else {
			nonStreamAdd++
		}
		if sp.LatencyMs > maxLatency {
			maxLatency = sp.LatencyMs
		}
		if minCreated == 0 || sp.CreatedAt < minCreated {
			minCreated = sp.CreatedAt
		}
		if sp.CreatedAt > maxCreated {
			maxCreated = sp.CreatedAt
		}
	}

	// 窗口快照（占比/样本量）无论有无新样本都要刷新：占比是「当下这个窗口」的
	// 观测值，重复拉取不新增样本但占比可能已经变化，页面要看到最新判定依据。
	if _, err := tx.ExecContext(ctx,
		`UPDATE lat_event
		    SET ratio_pct=?, sample_total=?, sample_hit=?, threshold_ms=?,
		        channel_name = CASE WHEN ?<>'' THEN ? ELSE channel_name END
		  WHERE id=?`,
		b.RatioPct, b.SampleTotal, b.SampleHit, b.ThresholdMs,
		b.ChannelName, b.ChannelName, eventID); err != nil {
		return 0, 0, err
	}

	if inserted > 0 {
		if _, err := tx.ExecContext(ctx,
			`UPDATE lat_event
			    SET hit_count = hit_count + ?,
			        stream_hits = stream_hits + ?,
			        nonstream_hits = nonstream_hits + ?,
			        max_latency_ms = MAX(max_latency_ms, ?),
			        last_seen = MAX(last_seen, ?),
			        first_seen = MIN(first_seen, ?)
			  WHERE id=?`,
			inserted, streamAdd, nonStreamAdd, maxLatency,
			maxCreated, minCreated, eventID); err != nil {
			return 0, 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return eventID, inserted, nil
}

// sampleTimeRange 返回样本的 created_at 最小值与最大值。
// 样本为空或时间全为 0 时返回 (0, 0)，由调用方决定回落值。
func sampleTimeRange(samples []Sample) (first, last int64) {
	for _, sp := range samples {
		if sp.CreatedAt <= 0 {
			continue
		}
		if first == 0 || sp.CreatedAt < first {
			first = sp.CreatedAt
		}
		if sp.CreatedAt > last {
			last = sp.CreatedAt
		}
	}
	return first, last
}

// upsertEvent 找当前合并键的未处置事件，无则新建；返回事件 id。
// 只查 status='unhandled'，故已处置事件永不接收新样本，同一渠道模型再次超标
// 即新建独立事件，不带入上次结论。
func upsertEvent(ctx context.Context, tx *sql.Tx, b Breach, now int64) (int64, error) {
	key := mergeKeyOf(b.StationID, b.ChannelID, b.ModelName)

	var eventID int64
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM lat_event WHERE merge_key=? AND status=?`,
		key, StatusUnhandled).Scan(&eventID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// first/last_seen 直接用样本的时间区间，不能初始化为 now 再靠
		// MAX(last_seen, 样本时间) 收敛：日志时间必然早于入库时间，那样
		// MAX 恒等于 now，last_seen 会退化成「入库时刻」——回溯补数据时
		// 全部事件都显示成刚刚触发，时间线完全失真。
		//
		// 样本区间为空（全是重复样本）时回落 now，避免写入零值。
		firstSeen, lastSeen := sampleTimeRange(b.Samples)
		if firstSeen == 0 {
			firstSeen, lastSeen = now, now
		}
		res, insErr := tx.ExecContext(ctx,
			`INSERT INTO lat_event(
				merge_key, station_id, channel_id, channel_name, model_name,
				threshold_ms, ratio_pct, sample_total, sample_hit, max_latency_ms,
				hit_count, stream_hits, nonstream_hits,
				first_seen, last_seen, status, created_at
			) VALUES (?,?,?,?,?,?,?,?,?,0,0,0,0,?,?,?,?)`,
			key, b.StationID, b.ChannelID, b.ChannelName, b.ModelName,
			b.ThresholdMs, b.RatioPct, b.SampleTotal, b.SampleHit,
			firstSeen, lastSeen, StatusUnhandled, now)
		if insErr != nil {
			return 0, insErr
		}
		return res.LastInsertId()
	case err != nil:
		return 0, err
	}
	return eventID, nil
}
