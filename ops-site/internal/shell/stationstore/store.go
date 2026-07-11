package stationstore

import (
	"database/sql"
	"fmt"
	"time"
)

// NS 是 station 配置在 localstore 中的命名空间（对应 station.db）。
const NS = "station"

// Record 是一条数据源站点配置（SK 为解密后的明文，仅内存态持有）。
type Record struct {
	ID        string
	Name      string
	BaseURL   string
	SK        string
	UID       int
	IsDefault bool
	Sort      int
}

// Migrations 返回建表 DDL（幂等）。sk_cipher/sk_nonce 分列存放密文与 nonce。
func Migrations() []string {
	return []string{`CREATE TABLE IF NOT EXISTS stations (
		id          TEXT PRIMARY KEY,
		name        TEXT NOT NULL,
		base_url    TEXT NOT NULL,
		uid         INTEGER NOT NULL,
		sk_cipher   BLOB NOT NULL,
		sk_nonce    BLOB NOT NULL,
		is_default  INTEGER NOT NULL DEFAULT 0,
		sort        INTEGER NOT NULL DEFAULT 0,
		updated_at  INTEGER NOT NULL
	)`}
}

// Store 用单个 SQLite 库 + AES 加解密器管理站点配置。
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

// List 返回全部站点（SK 解密），按 sort,id 升序。
func (s *Store) List() ([]Record, error) {
	rows, err := s.db.Query(`SELECT id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort
		FROM stations ORDER BY sort, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Record{}
	for rows.Next() {
		var r Record
		var ct, nonce []byte
		var isDef int
		if err := rows.Scan(&r.ID, &r.Name, &r.BaseURL, &r.UID, &ct, &nonce, &isDef, &r.Sort); err != nil {
			return nil, err
		}
		sk, err := s.cipher.open(ct, nonce)
		if err != nil {
			return nil, fmt.Errorf("decrypt sk for %q: %w", r.ID, err)
		}
		r.SK, r.IsDefault = sk, isDef == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// Get 按 id 取单站（SK 解密）。第二返回值表示是否存在。
func (s *Store) Get(id string) (Record, bool, error) {
	var r Record
	var ct, nonce []byte
	var isDef int
	err := s.db.QueryRow(`SELECT id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort
		FROM stations WHERE id=?`, id).
		Scan(&r.ID, &r.Name, &r.BaseURL, &r.UID, &ct, &nonce, &isDef, &r.Sort)
	if err == sql.ErrNoRows {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	sk, err := s.cipher.open(ct, nonce)
	if err != nil {
		return Record{}, false, fmt.Errorf("decrypt sk for %q: %w", id, err)
	}
	r.SK, r.IsDefault = sk, isDef == 1
	return r, true, nil
}

// Upsert 新增或更新站点。rec.SK 为空时保留原令牌（不覆盖）；IsDefault=true 时清其他站默认位。
func (s *Store) Upsert(rec Record) error {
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
		err = tx.QueryRow(`SELECT sk_cipher,sk_nonce FROM stations WHERE id=?`, rec.ID).Scan(&ct, &nonce)
		if err != nil {
			return fmt.Errorf("station %q 无原令牌且未提供新令牌: %w", rec.ID, err)
		}
	}

	isDef := 0
	if rec.IsDefault {
		isDef = 1
		if _, err = tx.Exec(`UPDATE stations SET is_default=0`); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`INSERT INTO stations (id,name,base_url,uid,sk_cipher,sk_nonce,is_default,sort,updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name, base_url=excluded.base_url, uid=excluded.uid,
			sk_cipher=excluded.sk_cipher, sk_nonce=excluded.sk_nonce,
			is_default=excluded.is_default, sort=excluded.sort, updated_at=excluded.updated_at`,
		rec.ID, rec.Name, rec.BaseURL, rec.UID, ct, nonce, isDef, rec.Sort, time.Now().Unix())
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Delete 按 id 删除站点。第二返回值表示是否命中行（不存在时为 false）。
func (s *Store) Delete(id string) (bool, error) {
	res, err := s.db.Exec(`DELETE FROM stations WHERE id=?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
