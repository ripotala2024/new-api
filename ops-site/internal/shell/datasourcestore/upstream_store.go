package datasourcestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrUpstreamNotFound 表示按 id 更新时目标行不存在（UPDATE 影响 0 行）。
// UpdateUpstream 语义是纯 UPDATE（非 upsert），行不存在时应显式报错而非静默成功。
var ErrUpstreamNotFound = errors.New("上游站点不存在")

// UpstreamTarget 是被监控的 newapi 上游站点登记项（迁自 balance.Target，SK 落库改加密）。
type UpstreamTarget struct {
	ID          int64
	Name        string
	BaseURL     string
	SK          string
	Threshold   float64
	Enabled     bool
	CreatedAt   int64
	UserID      int64
	ContactType string
	Contact     string
	InvoiceType string
	StarMarked       bool   // 重点渠道，UI 标星 + 排序置顶
	SiteType         string // 站点类型：new-api / sub2api / rpa，默认 new-api
	RPACurrency      string // RPA 站点余额币种：CNY / USD，非 rpa 留空
	LoginURLPattern  string // RPA 站点自定义登录页正则模式，留空走通用规则
}

// normalizeRPACurrency 归一 RPA 币种：仅 CNY/USD 有效，其余（含空）归为空串。
func normalizeRPACurrency(cur string) string {
	switch cur {
	case "CNY", "USD":
		return cur
	default:
		return ""
	}
}

// normalizeSiteType 归一站点类型：仅 new-api/sub2api/rpa 有效，空/未知归为 new-api。
func normalizeSiteType(siteType string) string {
	switch siteType {
	case "new-api", "sub2api", "rpa":
		return siteType
	default:
		return "new-api"
	}
}

// UpstreamHistory 是一次余额采集点（迁自 balance.HistoryPoint；ok=false 表示查询失败）。
// ScrapedToday/Month/Total 为 RPA 页面直抓的消耗（可空）；nil=未抓到，展示层回退推算。
type UpstreamHistory struct {
	ID           int64
	TargetID     int64
	Balance      float64
	OK           bool
	ErrMsg       string
	CheckedAt    int64
	ScrapedToday *float64
	ScrapedWeek  *float64
	ScrapedMonth *float64
	ScrapedTotal *float64
}

// UpstreamDailyRow 是 ds_upstream_daily 的一行（供 handler 趋势与日均）。
type UpstreamDailyRow struct {
	Date         string
	OpenBalance  float64
	CloseBalance float64
	Consumed     float64
	Recharged    float64
	MinBalance   float64
}

// CreateUpstream 新建监控站，created_at 用库端 strftime 秒级；SK 加密后存 sk_cipher/sk_nonce。
func (s *Store) CreateUpstream(ctx context.Context, t UpstreamTarget) (int64, error) {
	ct, nonce, err := s.cipher.seal(t.SK)
	if err != nil {
		return 0, err
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_targets(name, base_url, sk_cipher, sk_nonce, enabled, created_at, user_id, star_marked, site_type, rpa_currency, login_url_pattern)
		 VALUES(?, ?, ?, ?, ?, strftime('%s','now'), ?, ?, ?, ?, ?)`,
		t.Name, t.BaseURL, ct, nonce, boolToInt(t.Enabled), t.UserID, boolToInt(t.StarMarked), normalizeSiteType(t.SiteType), normalizeRPACurrency(t.RPACurrency), t.LoginURLPattern)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// CreateUpstreamTx 同 CreateUpstream，但在调用方给定的事务内执行（仍在 Store 内部以访问私有 cipher）。
// 供迁移把 target/history/daily 三段搬运绑定到单个事务，保证原子性。
func (s *Store) CreateUpstreamTx(ctx context.Context, tx *sql.Tx, t UpstreamTarget) (int64, error) {
	ct, nonce, err := s.cipher.seal(t.SK)
	if err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO ds_upstream_targets(name, base_url, sk_cipher, sk_nonce, enabled, created_at, user_id, star_marked, site_type, rpa_currency, login_url_pattern)
		 VALUES(?, ?, ?, ?, ?, strftime('%s','now'), ?, ?, ?, ?, ?)`,
		t.Name, t.BaseURL, ct, nonce, boolToInt(t.Enabled), t.UserID, boolToInt(t.StarMarked), normalizeSiteType(t.SiteType), normalizeRPACurrency(t.RPACurrency), t.LoginURLPattern)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetUpstream 按 id 取监控站（SK 解密），不存在返回 sql.ErrNoRows。
func (s *Store) GetUpstream(ctx context.Context, id int64) (UpstreamTarget, error) {
	var t UpstreamTarget
	var ct, nonce []byte
	var enabled int
	var starMarked int
	err := s.db.QueryRowContext(ctx,
		`SELECT t.id, t.name, t.base_url, t.sk_cipher, t.sk_nonce,
		        COALESCE(c.threshold,0), t.enabled, t.created_at, t.user_id,
		        COALESCE(c.contact_type,''), COALESCE(c.contact,''), COALESCE(c.invoice_type,''),
		        t.star_marked, COALESCE(NULLIF(t.site_type,''),'new-api'), COALESCE(t.rpa_currency,''),
		        COALESCE(t.login_url_pattern,'')
		 FROM ds_upstream_targets t
		 LEFT JOIN ds_balance_monitor_config c ON c.target_id = t.id
		 WHERE t.id = ?`, id).
		Scan(&t.ID, &t.Name, &t.BaseURL, &ct, &nonce, &t.Threshold, &enabled, &t.CreatedAt,
			&t.UserID, &t.ContactType, &t.Contact, &t.InvoiceType, &starMarked, &t.SiteType, &t.RPACurrency,
			&t.LoginURLPattern)
	if err != nil {
		return UpstreamTarget{}, err
	}
	t.Enabled = enabled != 0
	t.StarMarked = starMarked != 0
	t.SiteType = normalizeSiteType(t.SiteType)
	t.RPACurrency = normalizeRPACurrency(t.RPACurrency)
	if t.SK, err = s.cipher.open(ct, nonce); err != nil {
		return UpstreamTarget{}, fmt.Errorf("decrypt sk for upstream %d: %w", id, err)
	}
	return t, nil
}

// UpdateUpstream 更新监控站可变字段（不动 created_at）。SK 为空时保留原密文/nonce（更新场景保留原令牌）。
// base_url 为空时同样保留原值（前端编辑弹窗"留空即不改"与 SK 同构，避免误清空导致后续采集/测试连接失败）。
// 纯 UPDATE 语义：目标行不存在时返回 ErrUpstreamNotFound，避免带新 SK 更新不存在 id 时 UPDATE 影响 0 行却静默成功。
func (s *Store) UpdateUpstream(ctx context.Context, t UpstreamTarget) error {
	ct, nonce, err := s.upstreamSKForUpdate(ctx, t)
	if err != nil {
		return err
	}
	// site_type/rpa_currency 空值表示“不修改”，用 COALESCE(NULLIF(...)) 保留原值，
	// 与 base_url 同构——避免导入/更新时缺省覆盖掉 RPA 站点的类型与币种。
	// 非空时才归一（normalize 会把 "" 变成 "new-api"，故仅对非空调用）。
	siteType := t.SiteType
	if siteType != "" {
		siteType = normalizeSiteType(siteType)
	}
	currency := t.RPACurrency
	if currency != "" {
		currency = normalizeRPACurrency(currency)
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE ds_upstream_targets SET name=?, base_url=COALESCE(NULLIF(?, ''), base_url), sk_cipher=?, sk_nonce=?, enabled=?, user_id=?, star_marked=?, site_type=COALESCE(NULLIF(?, ''), site_type), rpa_currency=COALESCE(NULLIF(?, ''), rpa_currency), login_url_pattern=COALESCE(NULLIF(?, ''), login_url_pattern) WHERE id=?`,
		t.Name, t.BaseURL, ct, nonce, boolToInt(t.Enabled), t.UserID, boolToInt(t.StarMarked), siteType, currency, t.LoginURLPattern, t.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrUpstreamNotFound
	}
	return nil
}

// upstreamSKForUpdate 决定更新时落库的密文：SK 非空则重新加密，为空则复用原 sk_cipher/sk_nonce。
// 空 SK 且目标行不存在时，SELECT 无行返回 ErrUpstreamNotFound（与 UpdateUpstream 的 not-found 语义统一）。
func (s *Store) upstreamSKForUpdate(ctx context.Context, t UpstreamTarget) (ct, nonce []byte, err error) {
	if t.SK != "" {
		return s.cipher.seal(t.SK)
	}
	err = s.db.QueryRowContext(ctx, `SELECT sk_cipher,sk_nonce FROM ds_upstream_targets WHERE id=?`, t.ID).
		Scan(&ct, &nonce)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrUpstreamNotFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("upstream %d 读取原令牌失败: %w", t.ID, err)
	}
	return ct, nonce, nil
}

// DeleteUpstream 删除监控站。
func (s *Store) DeleteUpstream(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM ds_upstream_targets WHERE id=?`, id)
	return err
}

// ListEnabledUpstream 列出启用的监控站（供 poll job），SK 解密。
func (s *Store) ListEnabledUpstream(ctx context.Context) ([]UpstreamTarget, error) {
	return s.queryUpstreamTargets(ctx,
		`SELECT t.id, t.name, t.base_url, t.sk_cipher, t.sk_nonce,
		        COALESCE(c.threshold,0), t.enabled, t.created_at, t.user_id,
		        COALESCE(c.contact_type,''), COALESCE(c.contact,''), COALESCE(c.invoice_type,''),
		        t.star_marked, COALESCE(NULLIF(t.site_type,''),'new-api'), COALESCE(t.rpa_currency,''),
		        COALESCE(t.login_url_pattern,'')
		 FROM ds_upstream_targets t
		 LEFT JOIN ds_balance_monitor_config c ON c.target_id = t.id
		 WHERE t.enabled = 1 ORDER BY t.id`)
}

// ListAllUpstream 列出全部监控站（供前台列表），SK 解密。
func (s *Store) ListAllUpstream(ctx context.Context) ([]UpstreamTarget, error) {
	return s.queryUpstreamTargets(ctx,
		`SELECT t.id, t.name, t.base_url, t.sk_cipher, t.sk_nonce,
		        COALESCE(c.threshold,0), t.enabled, t.created_at, t.user_id,
		        COALESCE(c.contact_type,''), COALESCE(c.contact,''), COALESCE(c.invoice_type,''),
		        t.star_marked, COALESCE(NULLIF(t.site_type,''),'new-api'), COALESCE(t.rpa_currency,''),
		        COALESCE(t.login_url_pattern,'')
		 FROM ds_upstream_targets t
		 LEFT JOIN ds_balance_monitor_config c ON c.target_id = t.id
		 ORDER BY t.id`)
}

func (s *Store) queryUpstreamTargets(ctx context.Context, q string, args ...any) ([]UpstreamTarget, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UpstreamTarget
	for rows.Next() {
		var t UpstreamTarget
		var ct, nonce []byte
		var enabled, starMarked int
		if err := rows.Scan(&t.ID, &t.Name, &t.BaseURL, &ct, &nonce, &t.Threshold, &enabled, &t.CreatedAt,
			&t.UserID, &t.ContactType, &t.Contact, &t.InvoiceType, &starMarked, &t.SiteType, &t.RPACurrency, &t.LoginURLPattern); err != nil {
			return nil, err
		}
		t.StarMarked = starMarked != 0
		t.SiteType = normalizeSiteType(t.SiteType)
		t.RPACurrency = normalizeRPACurrency(t.RPACurrency)
		t.Enabled = enabled != 0
		if t.SK, err = s.cipher.open(ct, nonce); err != nil {
			return nil, fmt.Errorf("decrypt sk for upstream %d: %w", t.ID, err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// InsertUpstreamHistory 写一条采集点。
func (s *Store) InsertUpstreamHistory(ctx context.Context, p UpstreamHistory) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_history(target_id, balance, ok, err_msg, checked_at, scraped_today, scraped_week, scraped_month, scraped_total)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.TargetID, p.Balance, boolToInt(p.OK), p.ErrMsg, p.CheckedAt, p.ScrapedToday, p.ScrapedWeek, p.ScrapedMonth, p.ScrapedTotal)
	return err
}

// InsertUpstreamHistoryTx 同 InsertUpstreamHistory，但在调用方给定的事务内执行。
func (s *Store) InsertUpstreamHistoryTx(ctx context.Context, tx *sql.Tx, p UpstreamHistory) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO ds_upstream_history(target_id, balance, ok, err_msg, checked_at, scraped_today, scraped_week, scraped_month, scraped_total)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.TargetID, p.Balance, boolToInt(p.OK), p.ErrMsg, p.CheckedAt, p.ScrapedToday, p.ScrapedWeek, p.ScrapedMonth, p.ScrapedTotal)
	return err
}

// UpstreamHistorySince 取某 target 自 sinceSec 起的成功采集点（升序），供消耗计算与趋势。
func (s *Store) UpstreamHistorySince(ctx context.Context, targetID, sinceSec int64) ([]UpstreamHistory, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, target_id, balance, ok, err_msg, checked_at, scraped_today, scraped_week, scraped_month, scraped_total FROM ds_upstream_history
		 WHERE target_id = ? AND checked_at >= ? AND ok = 1 ORDER BY checked_at ASC`,
		targetID, sinceSec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanUpstreamHistory(rows)
}

// UpstreamLastSuccess 取某 target 最近一条成功采集点；无则返回 (zero, false)。
func (s *Store) UpstreamLastSuccess(ctx context.Context, targetID int64) (UpstreamHistory, bool, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, target_id, balance, ok, err_msg, checked_at, scraped_today, scraped_week, scraped_month, scraped_total FROM ds_upstream_history
		 WHERE target_id = ? AND ok = 1 ORDER BY checked_at DESC, id DESC LIMIT 1`,
		targetID)
	if err != nil {
		return UpstreamHistory{}, false, err
	}
	defer rows.Close()
	pts, err := scanUpstreamHistory(rows)
	if err != nil {
		return UpstreamHistory{}, false, err
	}
	if len(pts) == 0 {
		return UpstreamHistory{}, false, nil
	}
	return pts[0], true, nil
}

func scanUpstreamHistory(rows *sql.Rows) ([]UpstreamHistory, error) {
	var out []UpstreamHistory
	for rows.Next() {
		var p UpstreamHistory
		var ok int
		var msg sql.NullString
		var today, week, month, total sql.NullFloat64
		if err := rows.Scan(&p.ID, &p.TargetID, &p.Balance, &ok, &msg, &p.CheckedAt, &today, &week, &month, &total); err != nil {
			return nil, err
		}
		p.OK, p.ErrMsg = ok != 0, msg.String
		if today.Valid {
			p.ScrapedToday = &today.Float64
		}
		if week.Valid {
			p.ScrapedWeek = &week.Float64
		}
		if month.Valid {
			p.ScrapedMonth = &month.Float64
		}
		if total.Valid {
			p.ScrapedTotal = &total.Float64
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PurgeUpstreamHistoryBefore 删除 beforeSec 之前的原始点（7d 滚动清理）。
func (s *Store) PurgeUpstreamHistoryBefore(ctx context.Context, beforeSec int64) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM ds_upstream_history WHERE checked_at < ?`, beforeSec)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UpsertUpstreamDaily 写入/覆盖某 target 某日的聚合行（by target_id+date）。
func (s *Store) UpsertUpstreamDaily(ctx context.Context, targetID int64, date string, open, close, consumed, recharged, min float64) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ds_upstream_daily(target_id, date, open_balance, close_balance, consumed, recharged, min_balance)
		 VALUES(?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(target_id, date) DO UPDATE SET
		   open_balance=excluded.open_balance, close_balance=excluded.close_balance,
		   consumed=excluded.consumed, recharged=excluded.recharged, min_balance=excluded.min_balance`,
		targetID, date, open, close, consumed, recharged, min)
	return err
}

// UpsertUpstreamDailyTx 同 UpsertUpstreamDaily，但在调用方给定的事务内执行。
func (s *Store) UpsertUpstreamDailyTx(ctx context.Context, tx *sql.Tx, targetID int64, date string, open, close, consumed, recharged, min float64) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO ds_upstream_daily(target_id, date, open_balance, close_balance, consumed, recharged, min_balance)
		 VALUES(?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(target_id, date) DO UPDATE SET
		   open_balance=excluded.open_balance, close_balance=excluded.close_balance,
		   consumed=excluded.consumed, recharged=excluded.recharged, min_balance=excluded.min_balance`,
		targetID, date, open, close, consumed, recharged, min)
	return err
}

// UpstreamDailySince 取某 target 自 fromDate 起的日聚合行（升序）。
func (s *Store) UpstreamDailySince(ctx context.Context, targetID int64, fromDate string) ([]UpstreamDailyRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT date, open_balance, close_balance, consumed, recharged, min_balance
		 FROM ds_upstream_daily WHERE target_id = ? AND date >= ? ORDER BY date ASC`,
		targetID, fromDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UpstreamDailyRow
	for rows.Next() {
		var d UpstreamDailyRow
		if err := rows.Scan(&d.Date, &d.OpenBalance, &d.CloseBalance, &d.Consumed, &d.Recharged, &d.MinBalance); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
