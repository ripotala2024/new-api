package datasourcestore

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// NS 是数据源统一配置在 localstore 中的命名空间（对应 datasource.db）。
const NS = "datasource"

// ApplyMigrations 逐条执行建表/增列 DDL，容忍 ADD COLUMN 的 "duplicate column" 幂等错误。
// 生产路径由 localstore.DB 做同样容错；此函数供不经 localstore 的调用方（如测试）复用同一契约，
// 避免共享缓存库上重复执行非幂等 ALTER 时误报。
func ApplyMigrations(db *sql.DB) error {
	for _, ddl := range Migrations() {
		if _, err := db.Exec(ddl); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
				continue
			}
			return err
		}
	}
	return nil
}

// OperateRecord 是一条运营站点数据源配置（SK/AnalyticsSK 为解密后的明文，仅内存态持有）。
type OperateRecord struct {
	ID        string
	Name      string
	BaseURL   string
	SK        string
	UID       int
	IsDefault bool
	// IsMain 标记该站是否为「主站」。日志归集跨站追链时，上游请求 ID 只在主站集合内检索，
	// 用它把范围从全部站点缩小到主站，既精准又避免全站广播。
	IsMain bool
	// LatmonDisabled / ErrmonDisabled 控制是否关闭该站的延迟预警 / 报错监控后台定时拉取。
	// 零值 false 表示默认开启，保证存量数据与既有构造调用向后兼容；落库对应 latmon_enabled / errmon_enabled。
	LatmonDisabled bool
	ErrmonDisabled bool
	// AnalyticsURL / AnalyticsSK 为该运营站点对应分析站的嵌入地址（HTTPS origin）与共享签名密钥（≥32 字节）。
	// 均可选；AnalyticsSK 为空且 ClearAnalyticsSK=false 时，更新操作保留原密文不变。
	AnalyticsURL     string
	AnalyticsSK      string
	ClearAnalyticsSK bool
	Sort             int
}

// Migrations 返回建表 DDL（幂等）。sk_cipher/sk_nonce 分列存放密文与 nonce。
// Task 1: ds_operate_stations 表；Task 2: ds_linked_sites 表；Task 3: ds_upstream_* 三表。
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS ds_operate_stations (
			id          TEXT PRIMARY KEY,
			name        TEXT NOT NULL,
			base_url    TEXT NOT NULL,
			uid         INTEGER NOT NULL,
			sk_cipher   BLOB NOT NULL,
			sk_nonce    BLOB NOT NULL,
			is_default  INTEGER NOT NULL DEFAULT 0,
			sort        INTEGER NOT NULL DEFAULT 0,
			updated_at  INTEGER NOT NULL
		)`,
		// is_main 走增量 ADD COLUMN：新库建表后补列一次成功；旧库补列；已有列时靠
		// ApplyMigrations/localstore 的 duplicate-column 容错忽略。存量行默认 0=非主站。
		`ALTER TABLE ds_operate_stations ADD COLUMN is_main INTEGER NOT NULL DEFAULT 0`,
		// 延迟预警 / 报错监控站点级开关：增量补列，存量行默认 1=开启。
		`ALTER TABLE ds_operate_stations ADD COLUMN latmon_enabled INTEGER NOT NULL DEFAULT 1`,
		`ALTER TABLE ds_operate_stations ADD COLUMN errmon_enabled INTEGER NOT NULL DEFAULT 1`,
		// 各运营站点对应分析站的嵌入地址与加密签名密钥：增量补列，存量行默认空（未配置）。
		`ALTER TABLE ds_operate_stations ADD COLUMN analytics_url TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ds_operate_stations ADD COLUMN analytics_sk_cipher BLOB NOT NULL DEFAULT x''`,
		`ALTER TABLE ds_operate_stations ADD COLUMN analytics_sk_nonce BLOB NOT NULL DEFAULT x''`,
		`CREATE TABLE IF NOT EXISTS ds_linked_sites (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT NOT NULL,
			url        TEXT NOT NULL,
			icon       TEXT NOT NULL DEFAULT '',
			sort       INTEGER NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL
		)`,
		// region 走增量 ADD COLUMN：新库建表后补列一次成功；旧库补列；已有列时靠
		// localstore 的 duplicate-column 容错忽略。故意不写进 CREATE，避免同批次重复定义。
		`ALTER TABLE ds_linked_sites ADD COLUMN region TEXT NOT NULL DEFAULT ''`,
		// enabled 走增量 ADD COLUMN：默认 1=上线，保证历史数据升级后全部可见。
		`ALTER TABLE ds_linked_sites ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1`,
		// category 走增量 ADD COLUMN：区分 linked（关联系统，默认）与 ops（运维系统）。
		// 存量行升级后默认落 'linked'，关联系统语义无感不变。
		`ALTER TABLE ds_linked_sites ADD COLUMN category TEXT NOT NULL DEFAULT 'linked'`,
		// purpose 列已废弃（监控站点迁至独立的 ds_monitor_sites 表，见 monitor_site_store.go）。
		// 保留这条 DDL 只为两件事：① 让存量库的该列继续存在，避免 SELECT 报错；
		// ② 给 MigrateMonitorSitesFromLinked 提供可读的源数据。SQLite 不支持 DROP COLUMN
		// （3.35 前）也不该在升级路径上删用户数据，故列留着、代码不再读写它做寻址。
		`ALTER TABLE ds_linked_sites ADD COLUMN purpose TEXT NOT NULL DEFAULT ''`,
		// 监控站点表：移动端「监控」tab 的分段条由此表驱动，一行一段（按 sort 排序）。
		// 与 ds_linked_sites 分表的理由见 monitor_site_store.go 的 MonitorSite 注释。
		// 不存任何凭据——只是被内嵌的检测页地址（铁律 8 范围外，同 linked 站点）。
		`CREATE TABLE IF NOT EXISTS ds_monitor_sites (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			name       TEXT    NOT NULL,
			url        TEXT    NOT NULL,
			note       TEXT    NOT NULL DEFAULT '',
			sort       INTEGER NOT NULL DEFAULT 0,
			enabled    INTEGER NOT NULL DEFAULT 1,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS ds_upstream_targets (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			name         TEXT    NOT NULL,
			base_url     TEXT    NOT NULL,
			sk_cipher    BLOB    NOT NULL,
			sk_nonce     BLOB    NOT NULL,
			threshold    REAL    NOT NULL DEFAULT 0,
			enabled      INTEGER NOT NULL DEFAULT 1,
			created_at   INTEGER NOT NULL,
			user_id      INTEGER NOT NULL DEFAULT 0,
			contact_type TEXT    NOT NULL DEFAULT '',
			contact      TEXT    NOT NULL DEFAULT '',
			invoice_type TEXT    NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS ds_upstream_history (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			target_id  INTEGER NOT NULL,
			balance    REAL    NOT NULL,
			ok         INTEGER NOT NULL DEFAULT 1,
			err_msg    TEXT,
			checked_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ds_upstream_history_target_ts
			ON ds_upstream_history(target_id, checked_at)`,
		`CREATE TABLE IF NOT EXISTS ds_upstream_daily (
			id            INTEGER PRIMARY KEY AUTOINCREMENT,
			target_id     INTEGER NOT NULL,
			date          TEXT    NOT NULL,
			open_balance  REAL    NOT NULL,
			close_balance REAL    NOT NULL,
			consumed      REAL    NOT NULL DEFAULT 0,
			recharged     REAL    NOT NULL DEFAULT 0,
			min_balance   REAL    NOT NULL,
			UNIQUE(target_id, date)
		)`,
		`CREATE TABLE IF NOT EXISTS ds_sqlexec_ip_notes (
			station_id  TEXT    NOT NULL,
			ip          TEXT    NOT NULL,
			note        TEXT    NOT NULL DEFAULT '',
			updated_at  INTEGER NOT NULL,
			PRIMARY KEY (station_id, ip)
		)`,
		`CREATE TABLE IF NOT EXISTS ds_balance_monitor_config (
			target_id    INTEGER PRIMARY KEY,
			threshold    REAL NOT NULL DEFAULT 0,
			contact_type TEXT NOT NULL DEFAULT '',
			contact      TEXT NOT NULL DEFAULT '',
			invoice_type TEXT NOT NULL DEFAULT ''
		)`,
		// region 同款增量 ADD COLUMN：新库/旧库补列，已存在时靠 ApplyMigrations duplicate-column 容错忽略。
		`ALTER TABLE ds_upstream_targets ADD COLUMN star_marked INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE ds_upstream_targets ADD COLUMN site_type TEXT NOT NULL DEFAULT 'new-api'`,
		// RPA 站点专用：余额币种（CNY/USD）。非 rpa 站点留空，仅 rpa 展示/换算参考。
		`ALTER TABLE ds_upstream_targets ADD COLUMN rpa_currency TEXT NOT NULL DEFAULT ''`,
		// RPA 页面直抓消耗（可空）：抓到即页面官方数值，币种同 rpa_currency；NULL=该站/该次未抓到。
		// 展示层优先用抓取值，无则回退余额差推算值。仅 rpa 站点写入。
		`ALTER TABLE ds_upstream_history ADD COLUMN scraped_today REAL`,
		`ALTER TABLE ds_upstream_history ADD COLUMN scraped_month REAL`,
		`ALTER TABLE ds_upstream_history ADD COLUMN scraped_total REAL`,
		`ALTER TABLE ds_upstream_history ADD COLUMN scraped_week REAL`,
		// RPA 站点专用：自定义登录页 URL 正则模式（如 "^https://example\\.com/auth/"）。
		// 留空走通用规则；非空时 openRPATab 优先匹配此模式判定登录页。
		`ALTER TABLE ds_upstream_targets ADD COLUMN login_url_pattern TEXT NOT NULL DEFAULT ''`,
		// 渠道别名：非空时余额监控页只显示别名，遮蔽真实供应商身份（告警文案同样用别名）。
		// 空串=未设置，监控页回退显示真实 name。登记页始终显示真实 name + 别名副标。
		`ALTER TABLE ds_upstream_targets ADD COLUMN alias TEXT NOT NULL DEFAULT ''`,
		`CREATE TABLE IF NOT EXISTS ds_upstream_daily_consume (
			target_id  INTEGER NOT NULL,
			date       TEXT    NOT NULL,
			quota_usd  REAL    NOT NULL DEFAULT 0,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (target_id, date)
		)`,
		`CREATE TABLE IF NOT EXISTS ds_upstream_consume_total (
			target_id  INTEGER PRIMARY KEY,
			total_usd  REAL    NOT NULL DEFAULT 0,
			checked_at INTEGER NOT NULL
		)`,
		// 告警收敛状态：(站点, 告警类型) 维度记录已发次数/时刻/人工确认位。
		// 条件消失时删行=自动重置；ack 置位=提前静默（见 datasource.alertGate）。
		`CREATE TABLE IF NOT EXISTS alert_state (
			target_id  INTEGER NOT NULL,
			alert_type TEXT    NOT NULL,
			first_at   INTEGER NOT NULL,
			last_at    INTEGER NOT NULL,
			sent_count INTEGER NOT NULL,
			acked      INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (target_id, alert_type)
		)`,
	}
}

// Store 用单个 SQLite 库 + AES 加解密器管理三类数据源配置。
type Store struct {
	db     *sql.DB
	cipher *skCipher
}

// New 构造 Store，secret 为 OPS_SECRET_KEY 原始字节。
func New(db *sql.DB, secret []byte) (*Store, error) {
	c, err := newCipher(secret)
	if err != nil {
		return nil, err
	}
	return &Store{db: db, cipher: c}, nil
}

// ListOperate 返回全部运营站点（SK 与分析站 SK 解密），按 sort,id 升序。
func (s *Store) ListOperate() ([]OperateRecord, error) {
	rows, err := s.db.Query(`SELECT id,name,base_url,uid,sk_cipher,sk_nonce,is_default,is_main,latmon_enabled,errmon_enabled,analytics_url,analytics_sk_cipher,analytics_sk_nonce,sort
		FROM ds_operate_stations ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OperateRecord{}
	for rows.Next() {
		var r OperateRecord
		var ct, nonce, act, anonce []byte
		var isDef, isMain, latmonEn, errmonEn int
		if err := rows.Scan(&r.ID, &r.Name, &r.BaseURL, &r.UID, &ct, &nonce, &isDef, &isMain, &latmonEn, &errmonEn, &r.AnalyticsURL, &act, &anonce, &r.Sort); err != nil {
			return nil, err
		}
		sk, err := s.cipher.open(ct, nonce)
		if err != nil {
			return nil, fmt.Errorf("decrypt sk for %q: %w", r.ID, err)
		}
		if len(act) > 0 {
			ask, err := s.cipher.open(act, anonce)
			if err != nil {
				return nil, fmt.Errorf("decrypt analytics_sk for %q: %w", r.ID, err)
			}
			r.AnalyticsSK = ask
		}
		r.SK, r.IsDefault, r.IsMain = sk, isDef == 1, isMain == 1
		r.LatmonDisabled, r.ErrmonDisabled = latmonEn == 0, errmonEn == 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetOperate 按 id 取单个运营站点（SK 与分析站 SK 解密）。第二返回值表示是否存在。
func (s *Store) GetOperate(id string) (OperateRecord, bool, error) {
	var r OperateRecord
	var ct, nonce, act, anonce []byte
	var isDef, isMain, latmonEn, errmonEn int
	err := s.db.QueryRow(`SELECT id,name,base_url,uid,sk_cipher,sk_nonce,is_default,is_main,latmon_enabled,errmon_enabled,analytics_url,analytics_sk_cipher,analytics_sk_nonce,sort
		FROM ds_operate_stations WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.BaseURL, &r.UID, &ct, &nonce, &isDef, &isMain, &latmonEn, &errmonEn, &r.AnalyticsURL, &act, &anonce, &r.Sort)
	if err == sql.ErrNoRows {
		return OperateRecord{}, false, nil
	}
	if err != nil {
		return OperateRecord{}, false, err
	}
	sk, err := s.cipher.open(ct, nonce)
	if err != nil {
		return OperateRecord{}, false, fmt.Errorf("decrypt sk for %q: %w", id, err)
	}
	if len(act) > 0 {
		ask, err := s.cipher.open(act, anonce)
		if err != nil {
			return OperateRecord{}, false, fmt.Errorf("decrypt analytics_sk for %q: %w", id, err)
		}
		r.AnalyticsSK = ask
	}
	r.SK, r.IsDefault, r.IsMain = sk, isDef == 1, isMain == 1
	r.LatmonDisabled, r.ErrmonDisabled = latmonEn == 0, errmonEn == 0
	return r, true, nil
}

// UpsertOperate 新增或更新运营站点。rec.SK 为空时保留原令牌（不覆盖）；
// rec.AnalyticsSK 为空且 ClearAnalyticsSK=false 时保留原分析站密钥（新增无原值则落空）；
// IsDefault=true 时清其他站默认位。
func (s *Store) UpsertOperate(rec OperateRecord) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// SK 落库：非空则重新加密；为空则复用原密文/nonce（更新场景保留原令牌）。
	var ct, nonce []byte
	if rec.SK != "" {
		ct, nonce, err = s.cipher.seal(rec.SK)
		if err != nil {
			return err
		}
	} else {
		err = tx.QueryRow(`SELECT sk_cipher,sk_nonce FROM ds_operate_stations WHERE id=?`, rec.ID).Scan(&ct, &nonce)
		if err != nil {
			return fmt.Errorf("operate station %q 无原令牌且未提供新令牌: %w", rec.ID, err)
		}
	}

	// 分析站 SK 落库：支持显式清空、更新加密、留空沿用原密文（新增默认空）。
	act, anonce := []byte{}, []byte{}
	if rec.ClearAnalyticsSK {
		// 显式清空：保持空字节切片
	} else if rec.AnalyticsSK != "" {
		act, anonce, err = s.cipher.seal(rec.AnalyticsSK)
		if err != nil {
			return err
		}
	} else {
		var prevCT, prevNonce []byte
		if qerr := tx.QueryRow(`SELECT analytics_sk_cipher,analytics_sk_nonce FROM ds_operate_stations WHERE id=?`, rec.ID).Scan(&prevCT, &prevNonce); qerr == nil {
			if prevCT != nil {
				act = prevCT
			}
			if prevNonce != nil {
				anonce = prevNonce
			}
		} else if qerr != sql.ErrNoRows {
			return qerr
		}
	}

	if rec.IsDefault {
		if _, err = tx.Exec(`UPDATE ds_operate_stations SET is_default=0`); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`INSERT INTO ds_operate_stations (id,name,base_url,uid,sk_cipher,sk_nonce,is_default,is_main,latmon_enabled,errmon_enabled,analytics_url,analytics_sk_cipher,analytics_sk_nonce,sort,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, base_url=excluded.base_url, uid=excluded.uid,
			sk_cipher=excluded.sk_cipher, sk_nonce=excluded.sk_nonce,
			is_default=excluded.is_default, is_main=excluded.is_main,
			latmon_enabled=excluded.latmon_enabled, errmon_enabled=excluded.errmon_enabled,
			analytics_url=excluded.analytics_url,
			analytics_sk_cipher=excluded.analytics_sk_cipher, analytics_sk_nonce=excluded.analytics_sk_nonce,
			sort=excluded.sort, updated_at=excluded.updated_at`,
		rec.ID, rec.Name, rec.BaseURL, rec.UID, ct, nonce,
		boolToInt(rec.IsDefault), boolToInt(rec.IsMain),
		boolToInt(!rec.LatmonDisabled), boolToInt(!rec.ErrmonDisabled),
		rec.AnalyticsURL, act, anonce,
		rec.Sort, time.Now().Unix())
	if err != nil {
		return err
	}
	return tx.Commit()
}

// InsertOperateCiphertext 原样插入一条已加密的运营站点记录（不解密不重加密），供旧库迁移搬运密文使用。
func (s *Store) InsertOperateCiphertext(rec OperateRecord, skCipher, skNonce []byte) error {
	_, err := s.db.Exec(`INSERT INTO ds_operate_stations (id,name,base_url,uid,sk_cipher,sk_nonce,is_default,is_main,latmon_enabled,errmon_enabled,sort,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		rec.ID, rec.Name, rec.BaseURL, rec.UID, skCipher, skNonce,
		boolToInt(rec.IsDefault), boolToInt(rec.IsMain),
		boolToInt(!rec.LatmonDisabled), boolToInt(!rec.ErrmonDisabled),
		rec.Sort, time.Now().Unix())
	return err
}

// InsertOperateCiphertextTx 同 InsertOperateCiphertext，但在调用方给定的事务内执行，
// 供迁移把整段搬运绑定到单个事务以保证原子性（全部成功才 commit，任一失败整体 rollback）。
func (s *Store) InsertOperateCiphertextTx(tx *sql.Tx, rec OperateRecord, skCipher, skNonce []byte) error {
	_, err := tx.Exec(`INSERT INTO ds_operate_stations (id,name,base_url,uid,sk_cipher,sk_nonce,is_default,is_main,latmon_enabled,errmon_enabled,sort,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		rec.ID, rec.Name, rec.BaseURL, rec.UID, skCipher, skNonce,
		boolToInt(rec.IsDefault), boolToInt(rec.IsMain),
		boolToInt(!rec.LatmonDisabled), boolToInt(!rec.ErrmonDisabled),
		rec.Sort, time.Now().Unix())
	return err
}

// WithTx 在单个事务内执行 fn：fn 返回 nil 则 commit，返回 error 则 rollback 并把 error 原样返回。
// 供迁移等需要多步写入原子性的场景使用，避免中途失败残留部分行。
func (s *Store) WithTx(fn func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteOperate 按 id 删除运营站点。第二返回值表示是否命中行（不存在时为 false）。
func (s *Store) DeleteOperate(id string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM ds_operate_stations WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// IPNote 是某站点白名单中一条 IP 的备注（ip 为纯 IP/CIDR，note 可空）。
type IPNote struct {
	IP   string
	Note string
}

// ListIPNotes 返回 stationID 下 ip->note 映射；无备注返回空 map（非 nil）。
func (s *Store) ListIPNotes(stationID string) (map[string]string, error) {
	rows, err := s.db.Query(`SELECT ip, note FROM ds_sqlexec_ip_notes WHERE station_id=?`, stationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var ip, note string
		if err := rows.Scan(&ip, &note); err != nil {
			return nil, err
		}
		out[ip] = note
	}
	return out, rows.Err()
}

// ReplaceIPNotes 全量替换 stationID 的备注集合：事务内先删旧行，再插入 note 非空项。
// note 为空的条目不落库（等价于删除该 IP 的备注）。
func (s *Store) ReplaceIPNotes(stationID string, notes []IPNote) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM ds_sqlexec_ip_notes WHERE station_id=?`, stationID); err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, n := range notes {
		if n.IP == "" || n.Note == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO ds_sqlexec_ip_notes (station_id,ip,note,updated_at)
			VALUES (?,?,?,?)`, stationID, n.IP, n.Note, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// BackfillMonitorConfig 幂等把 ds_upstream_targets 的旧监控列灌入 ds_balance_monitor_config。
// INSERT OR IGNORE：已存在的 target_id 不覆盖，保护用户在监控页改过的配置。随启动跑一次。
func (s *Store) BackfillMonitorConfig(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO ds_balance_monitor_config(target_id, threshold, contact_type, contact, invoice_type)
		 SELECT id, threshold, contact_type, contact, invoice_type FROM ds_upstream_targets`)
	return err
}
