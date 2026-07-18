// 回归测试：旧库（历史遗留 schema，未必有 NOT NULL 约束）里可空文本列存的是真 NULL
// （而不是空串），迁移扫描用非指针 string 接收会导致
// "sql: Scan error converting NULL to string is unsupported"，从而使该段迁移事务整体
// rollback（Task8 事务原子性）。本文件复现该场景：balance_target 的
// contact_type/contact/invoice_type、balance_history 的 err_msg、portal_sites 的
// icon、stations 的 name/base_url 均可能为 NULL。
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

// seedLegacyBalanceNullTextCols 造旧 balance.db：表结构不带 NOT NULL（模拟历史遗留 schema），
// 插入一条 target（contact_type/contact/invoice_type 为真 NULL）和一条 history
// （ok=1，err_msg 为真 NULL —— 现网 ok=1 时 err_msg 惯例为 NULL 的真实场景）。
func seedLegacyBalanceNullTextCols(t *testing.T, path, name, baseURL, sk string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE balance_target (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		name         TEXT,
		base_url     TEXT,
		sk           TEXT,
		threshold    REAL,
		enabled      INTEGER,
		created_at   INTEGER,
		user_id      INTEGER,
		contact_type TEXT,
		contact      TEXT,
		invoice_type TEXT
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE balance_history (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		target_id  INTEGER,
		balance    REAL,
		ok         INTEGER,
		err_msg    TEXT,
		checked_at INTEGER
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`CREATE TABLE balance_daily (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		target_id     INTEGER,
		date          TEXT,
		open_balance  REAL,
		close_balance REAL,
		consumed      REAL,
		recharged     REAL,
		min_balance   REAL,
		UNIQUE(target_id, date)
	)`)
	require.NoError(t, err)
	res, err := db.Exec(`INSERT INTO balance_target(name, base_url, sk, threshold, enabled, created_at, user_id, contact_type, contact, invoice_type)
		VALUES(?, ?, ?, 10, 1, 1700000000, 1, NULL, NULL, NULL)`, name, baseURL, sk)
	require.NoError(t, err)
	oldID, err := res.LastInsertId()
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO balance_history(target_id, balance, ok, err_msg, checked_at) VALUES(?, 99.5, 1, NULL, 1700000100)`, oldID)
	require.NoError(t, err)
}

// seedLegacyPortalNullIcon 造旧 portal.db：icon 列无 NOT NULL 约束，插入一条 icon 为真 NULL 的书签。
func seedLegacyPortalNullIcon(t *testing.T, path, name, url string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE portal_sites (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT,
		url        TEXT,
		icon       TEXT,
		sort       INTEGER,
		updated_at INTEGER
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO portal_sites (name,url,icon,sort,updated_at) VALUES (?,?,NULL,1,1700000000)`, name, url)
	require.NoError(t, err)
}

// seedLegacyStationNullText 造旧 station.db：name/base_url 列无 NOT NULL 约束，插入一条两者均为真 NULL 的站点
// （sk_cipher/sk_nonce 仍需真实密文，复用临时 store seal 出来）。
func seedLegacyStationNullText(t *testing.T, path, id string, uid int, sk string, secret []byte) {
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
		ID: id, Name: "临时", BaseURL: "https://tmp.com", UID: uid, SK: sk, IsDefault: true, Sort: 0,
	}))
	var cipher, nonce []byte
	require.NoError(t, tmpDB.QueryRow(`SELECT sk_cipher, sk_nonce FROM ds_operate_stations WHERE id=?`, id).
		Scan(&cipher, &nonce))

	db, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE stations (
		id          TEXT PRIMARY KEY,
		name        TEXT,
		base_url    TEXT,
		uid         INTEGER,
		sk_cipher   BLOB NOT NULL,
		sk_nonce    BLOB NOT NULL,
		is_default  INTEGER,
		sort        INTEGER,
		updated_at  INTEGER
	)`)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO stations (id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort,updated_at)
		VALUES (?,NULL,NULL,?,?,?,1,0,1700000000)`, id, uid, cipher, nonce)
	require.NoError(t, err)
}

// TestMigrateUpstreamHistoryNullErrMsgNoRollback 复现生产事故：balance_history.err_msg 为真 NULL
// （ok=1 惯例场景）时，扫描不应失败，整段迁移（targets/history/daily）不应因此整体 rollback。
func TestMigrateUpstreamHistoryNullErrMsgNoRollback(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "balance.db")
	seedLegacyBalanceNullTextCols(t, oldPath, "up-null", "https://null.com", "sk-null")
	dst := newDSStoreAtDir(t, dir)
	secret := []byte("0123456789abcdef0123456789abcdef")

	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))

	list, err := dst.ListAllUpstream(context.Background())
	require.NoError(t, err)
	require.Len(t, list, 1, "err_msg 为 NULL 不应导致 target 段迁移整体 rollback")
	assert.Equal(t, "", list[0].ContactType, "旧库 NULL 文本列迁移后应为空串")
	assert.Equal(t, "", list[0].Contact)
	assert.Equal(t, "", list[0].InvoiceType)

	hist, err := dst.UpstreamHistorySince(context.Background(), list[0].ID, 0)
	require.NoError(t, err)
	require.Len(t, hist, 1, "err_msg 为 NULL 的 history 行应被迁移，不应因扫描失败被跳过")
	assert.Equal(t, "", hist[0].ErrMsg, "NULL err_msg 迁移后应为空串")

	assert.FileExists(t, oldPath+".migrated.bak", "整段迁移成功后旧库应改名为 .migrated.bak")
	assert.NoFileExists(t, oldPath)
}

// TestMigrateLinkedSitesNullIcon 验证 portal_sites.icon 为真 NULL 时迁移成功、落库为空串。
func TestMigrateLinkedSitesNullIcon(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "portal.db")
	seedLegacyPortalNullIcon(t, oldPath, "站点-null", "https://null.com")
	dst := newDSStoreAtDir(t, dir)

	require.NoError(t, Migrate(dir, dst, []byte("0123456789abcdef0123456789abcdef"), slog.Default()))

	list, err := dst.ListLinked("linked")
	require.NoError(t, err)
	require.Len(t, list, 1, "icon 为 NULL 不应导致该行迁移失败")
	assert.Equal(t, "", list[0].Icon, "NULL icon 迁移后应为空串")
	assert.FileExists(t, oldPath+".migrated.bak")
	assert.NoFileExists(t, oldPath)
}

// TestMigrateOperateStationsNullNameBaseURL 验证 stations.name/base_url 为真 NULL 时迁移成功、落库为空串。
func TestMigrateOperateStationsNullNameBaseURL(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "station.db")
	secret := []byte("0123456789abcdef0123456789abcdef")
	seedLegacyStationNullText(t, oldPath, "main-null", 1, "sk-op-null", secret)
	dst := newDSStoreAtDir(t, dir)

	require.NoError(t, Migrate(dir, dst, secret, slog.Default()))

	got, ok, err := dst.GetOperate("main-null")
	require.NoError(t, err)
	require.True(t, ok, "name/base_url 为 NULL 不应导致该运营站点迁移失败")
	assert.Equal(t, "", got.Name, "NULL name 迁移后应为空串")
	assert.Equal(t, "", got.BaseURL, "NULL base_url 迁移后应为空串")
	assert.Equal(t, "sk-op-null", got.SK, "密文应能正常解密")
	assert.FileExists(t, oldPath+".migrated.bak")
	assert.NoFileExists(t, oldPath)
}
