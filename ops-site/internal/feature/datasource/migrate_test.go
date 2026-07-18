package datasource

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"

	_ "github.com/glebarez/go-sqlite" // 注册纯 Go sqlite driver（名为 "sqlite"）
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

// newDSStoreAtDir 在 dir 下打开 datasource.db 并建表，返回 datasourcestore.Store。
func newDSStoreAtDir(t *testing.T, dir string) *datasourcestore.Store {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "datasource.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	for _, ddl := range datasourcestore.Migrations() {
		_, err := db.Exec(ddl)
		require.NoError(t, err)
	}
	s, err := datasourcestore.New(db, []byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	return s
}

// seedLegacyBalance 造旧 balance.db：建 balance_target/balance_history/balance_daily 表并插入一条明文 SK 的 target。
func seedLegacyBalance(t *testing.T, path, name, baseURL, sk string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE balance_target (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		name         TEXT    NOT NULL,
		base_url     TEXT    NOT NULL,
		sk           TEXT    NOT NULL,
		threshold    REAL    NOT NULL DEFAULT 0,
		enabled      INTEGER NOT NULL DEFAULT 1,
		created_at   INTEGER NOT NULL,
		user_id      INTEGER NOT NULL DEFAULT 0,
		contact_type TEXT    NOT NULL DEFAULT '',
		contact      TEXT    NOT NULL DEFAULT '',
		invoice_type TEXT    NOT NULL DEFAULT ''
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE balance_history (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		target_id  INTEGER NOT NULL,
		balance    REAL    NOT NULL,
		ok         INTEGER NOT NULL DEFAULT 1,
		err_msg    TEXT,
		checked_at INTEGER NOT NULL
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE balance_daily (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		target_id     INTEGER NOT NULL,
		date          TEXT    NOT NULL,
		open_balance  REAL    NOT NULL,
		close_balance REAL    NOT NULL,
		consumed      REAL    NOT NULL DEFAULT 0,
		recharged     REAL    NOT NULL DEFAULT 0,
		min_balance   REAL    NOT NULL,
		UNIQUE(target_id, date)
	)`)
	require.NoError(t, err)
	res, err := db.Exec(`INSERT INTO balance_target(name, base_url, sk, threshold, enabled, created_at, user_id, contact_type, contact, invoice_type)
		VALUES(?, ?, ?, 10, 1, 1700000000, 1, 'wechat', 'c1', 'personal')`, name, baseURL, sk)
	require.NoError(t, err)
	oldID, err := res.LastInsertId()
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO balance_history(target_id, balance, ok, err_msg, checked_at) VALUES(?, 99.5, 1, '', 1700000100)`, oldID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO balance_daily(target_id, date, open_balance, close_balance, consumed, recharged, min_balance)
		VALUES(?, '2024-01-01', 100, 90, 10, 0, 88)`, oldID)
	require.NoError(t, err)
}

// seedLegacyStation 造旧 station.db：建 stations 表并插入一条已加密（AES-GCM seal）的站点。
// 密文通过临时 datasourcestore（同 secret）UpsertOperate 产出，再原样拷贝 sk_cipher/sk_nonce 到旧库结构，
// 确保测试真实验证"密文原样搬运后仍能用同一 secret 解密"，而不依赖包内未导出 seal。
func seedLegacyStation(t *testing.T, path, id, baseURL string, uid int, sk string, secret []byte) {
	t.Helper()
	tmpDB, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	defer tmpDB.Close()
	for _, ddl := range datasourcestore.Migrations() {
		_, err := tmpDB.Exec(ddl)
		require.NoError(t, err)
	}
	tmpStore, err := datasourcestore.New(tmpDB, secret)
	require.NoError(t, err)
	require.NoError(t, tmpStore.UpsertOperate(datasourcestore.OperateRecord{
		ID: id, Name: "临时", BaseURL: baseURL, UID: uid, SK: sk, IsDefault: true, Sort: 0,
	}))
	var cipher, nonce []byte
	require.NoError(t, tmpDB.QueryRow(`SELECT sk_cipher, sk_nonce FROM ds_operate_stations WHERE id=?`, id).
		Scan(&cipher, &nonce))

	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE stations (
		id          TEXT PRIMARY KEY,
		name        TEXT NOT NULL,
		base_url    TEXT NOT NULL,
		uid         INTEGER NOT NULL,
		sk_cipher   BLOB NOT NULL,
		sk_nonce    BLOB NOT NULL,
		is_default  INTEGER NOT NULL DEFAULT 0,
		sort        INTEGER NOT NULL DEFAULT 0,
		updated_at  INTEGER NOT NULL
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO stations (id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort,updated_at)
		VALUES (?,?,?,?,?,?,1,0,1700000000)`, id, "主站", baseURL, uid, cipher, nonce)
	require.NoError(t, err)
}

// seedLegacyPortal 造旧 portal.db：建 portal_sites 表并插入一条书签。
func seedLegacyPortal(t *testing.T, path, name, url, icon string, sort int) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE portal_sites (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT NOT NULL,
		url        TEXT NOT NULL,
		icon       TEXT NOT NULL DEFAULT '',
		sort       INTEGER NOT NULL DEFAULT 0,
		updated_at INTEGER NOT NULL
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO portal_sites (name,url,icon,sort,updated_at) VALUES (?,?,?,?,1700000000)`,
		name, url, icon, sort)
	require.NoError(t, err)
}

func TestMigrateUpstreamEncryptsPlaintextSK(t *testing.T) {
	dir := t.TempDir()
	// 造旧 balance.db：明文 sk
	seedLegacyBalance(t, filepath.Join(dir, "balance.db"), "up1", "https://u.com", "plain-sk")
	dst := newDSStoreAtDir(t, dir) // helper：在 dir 打开 datasource.db + New
	secret := []byte("0123456789abcdef0123456789abcdef")
	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))

	list, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "plain-sk", list[0].SK) // 迁移后能解密回原明文
	assert.FileExists(t, filepath.Join(dir, "balance.db.migrated.bak"))
	assert.NoFileExists(t, filepath.Join(dir, "balance.db"))
}

// TestMigrateUpstreamPreservesMonitorConfig 验证迁移旧 balance_target 时，threshold/contact_type/
// contact/invoice_type 被写入新库 ds_balance_monitor_config（而非随 CreateUpstreamTx 静默丢弃）。
// seedLegacyBalance 插入的值：threshold=10, contact_type='wechat', contact='c1', invoice_type='personal'。
func TestMigrateUpstreamPreservesMonitorConfig(t *testing.T) {
	dir := t.TempDir()
	seedLegacyBalance(t, filepath.Join(dir, "balance.db"), "up1", "https://u.com", "plain-sk")
	dst := newDSStoreAtDir(t, dir)
	secret := []byte("0123456789abcdef0123456789abcdef")
	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))

	list, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, 10.0, list[0].Threshold)
	assert.Equal(t, "wechat", list[0].ContactType)
	assert.Equal(t, "c1", list[0].Contact)
	assert.Equal(t, "personal", list[0].InvoiceType)
}

func TestMigrateIdempotent(t *testing.T) {
	dir := t.TempDir()
	seedLegacyBalance(t, filepath.Join(dir, "balance.db"), "up1", "https://u.com", "sk")
	dst := newDSStoreAtDir(t, dir)
	secret := []byte("0123456789abcdef0123456789abcdef")
	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))
	require.NoError(t, Migrate(dir, dst, secret, slog.Default())) // 第二次跳过
	list, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	assert.Len(t, list, 1) // 不重复插入
}

func TestMigrateOperatePreservesCiphertext(t *testing.T) {
	dir := t.TempDir()
	// 造旧 station.db：已加密 BLOB（用同一 secret seal）
	seedLegacyStation(t, filepath.Join(dir, "station.db"), "main", "https://a.com", 1, "sk-op", []byte("0123456789abcdef0123456789abcdef"))
	dst := newDSStoreAtDir(t, dir)
	require.NoError(t, Migrate(dir, dst, []byte("0123456789abcdef0123456789abcdef"), slog.Default()))
	got, ok, err := dst.GetOperate("main")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, "sk-op", got.SK)
}

// TestMigrateHistoryDailyRemapTargetID 验证 balance_history/balance_daily 的 target_id 迁移后映射到新主键。
func TestMigrateHistoryDailyRemapTargetID(t *testing.T) {
	dir := t.TempDir()
	seedLegacyBalance(t, filepath.Join(dir, "balance.db"), "up1", "https://u.com", "sk")
	dst := newDSStoreAtDir(t, dir)
	secret := []byte("0123456789abcdef0123456789abcdef")
	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))

	list, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	require.Len(t, list, 1)
	newID := list[0].ID

	hist, err := dst.UpstreamHistorySince(context.Background(), newID, 0)
	require.NoError(t, err)
	require.Len(t, hist, 1)
	assert.Equal(t, 99.5, hist[0].Balance)

	daily, err := dst.UpstreamDailySince(context.Background(), newID, "2024-01-01")
	require.NoError(t, err)
	require.Len(t, daily, 1)
	assert.Equal(t, 10.0, daily[0].Consumed)
}

// TestMigrateLinkedSites 验证 portal_sites 迁移进 ds_linked_sites。
func TestMigrateLinkedSites(t *testing.T) {
	dir := t.TempDir()
	seedLegacyPortal(t, filepath.Join(dir, "portal.db"), "站点A", "https://a.com", "icon-a", 1)
	dst := newDSStoreAtDir(t, dir)
	require.NoError(t, Migrate(dir, dst, []byte("0123456789abcdef0123456789abcdef"), slog.Default()))

	list, err := dst.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "站点A", list[0].Name)
	assert.FileExists(t, filepath.Join(dir, "portal.db.migrated.bak"))
	assert.NoFileExists(t, filepath.Join(dir, "portal.db"))
}

// TestMigrateMissingLegacyFilesNoop 验证旧库文件不存在时 Migrate 直接跳过，不报错。
func TestMigrateMissingLegacyFilesNoop(t *testing.T) {
	dir := t.TempDir()
	dst := newDSStoreAtDir(t, dir)
	require.NoError(t, Migrate(dir, dst, []byte("0123456789abcdef0123456789abcdef"), slog.Default()))

	ops, err := dst.ListOperate()
	require.NoError(t, err)
	assert.Empty(t, ops)
	up, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	assert.Empty(t, up)
	linked, err := dst.ListLinked("linked")
	require.NoError(t, err)
	assert.Empty(t, linked)
}

// seedLegacyBalanceTwoRowsSecondBad 造旧 balance.db：两条 balance_target 行，第二行 threshold
// 列存入非数值文本，使 copyUpstreamTargets 扫描第二行时报错（第一行已经过 CreateUpstreamTx 插入新库）。
// 用于验证"段内中途失败"场景：目标表在失败前已有部分行落地，事务应整体 rollback。
func seedLegacyBalanceTwoRowsSecondBad(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE balance_target (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		name         TEXT    NOT NULL,
		base_url     TEXT    NOT NULL,
		sk           TEXT    NOT NULL,
		threshold    REAL    NOT NULL DEFAULT 0,
		enabled      INTEGER NOT NULL DEFAULT 1,
		created_at   INTEGER NOT NULL,
		user_id      INTEGER NOT NULL DEFAULT 0,
		contact_type TEXT    NOT NULL DEFAULT '',
		contact      TEXT    NOT NULL DEFAULT '',
		invoice_type TEXT    NOT NULL DEFAULT ''
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE balance_history (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		target_id  INTEGER NOT NULL,
		balance    REAL    NOT NULL,
		ok         INTEGER NOT NULL DEFAULT 1,
		err_msg    TEXT,
		checked_at INTEGER NOT NULL
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE balance_daily (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		target_id     INTEGER NOT NULL,
		date          TEXT    NOT NULL,
		open_balance  REAL    NOT NULL,
		close_balance REAL    NOT NULL,
		consumed      REAL    NOT NULL DEFAULT 0,
		recharged     REAL    NOT NULL DEFAULT 0,
		min_balance   REAL    NOT NULL,
		UNIQUE(target_id, date)
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO balance_target(name, base_url, sk, threshold, enabled, created_at, user_id, contact_type, contact, invoice_type)
		VALUES('up1', 'https://u1.com', 'sk-1', 10, 1, 1700000000, 1, 'wechat', 'c1', 'personal')`)
	require.NoError(t, err)
	// 第二行 threshold 存入非数值文本（SQLite REAL 列无严格类型约束，允许写入），
	// 扫描到该行时 rows.Scan 报错，模拟"某段迁移中途失败"。
	_, err = db.Exec(`INSERT INTO balance_target(name, base_url, sk, threshold, enabled, created_at, user_id, contact_type, contact, invoice_type)
		VALUES('up2', 'https://u2.com', 'sk-2', 'not-a-number', 1, 1700000001, 1, 'wechat', 'c2', 'personal')`)
	require.NoError(t, err)
}

// TestMigrateUpstreamPartialFailureRollsBack 验证：段内第 2 行导致扫描失败时，
// ①目标表迁移后恢复为空（不留第 1 行残留）；②旧库未被改名（.bak 不存在）；
// ③修复坏数据后再次调用 Migrate 能成功完整迁移全部行。
func TestMigrateUpstreamPartialFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "balance.db")
	seedLegacyBalanceTwoRowsSecondBad(t, oldPath)
	dst := newDSStoreAtDir(t, dir)
	secret := []byte("0123456789abcdef0123456789abcdef")

	// 第一次 Migrate：段内第 2 行扫描失败，migrateUpstream 仅 logger.Error，不返回 error。
	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))

	// ① 目标表应恢复为空：第 1 行不应残留（事务整体 rollback）。
	list, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	assert.Empty(t, list, "部分失败后目标表应恢复为空，不留残行")

	// ② 旧库未被改名，仍是原始 balance.db。
	assert.FileExists(t, oldPath)
	assert.NoFileExists(t, oldPath+".migrated.bak")

	// 修复坏数据：把第 2 行 threshold 改回合法数值。
	fixDB, err := sql.Open("sqlite", oldPath)
	require.NoError(t, err)
	_, err = fixDB.Exec(`UPDATE balance_target SET threshold = 5 WHERE name = 'up2'`)
	require.NoError(t, err)
	require.NoError(t, fixDB.Close())

	// ③ 再次调用 Migrate：因目标表仍为空、旧库仍存在、无 .bak，应重新完整迁移两行。
	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))
	list2, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	require.Len(t, list2, 2, "重试后应完整迁移全部行")
	assert.FileExists(t, oldPath+".migrated.bak")
	assert.NoFileExists(t, oldPath)
}
