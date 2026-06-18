// Package localstore 按命名空间分库管理本地 SQLite，删功能即删文件。
package localstore

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "github.com/glebarez/go-sqlite" // 注册纯 Go sqlite driver（名为 "sqlite"）
)

// Store 管理多命名空间的 SQLite 句柄，按 ns 分库。
type Store struct {
	dir string
	mu  sync.Mutex
	dbs map[string]*sql.DB
}

// New 用数据目录构造 Store。
func New(dir string) *Store {
	return &Store{dir: dir, dbs: map[string]*sql.DB{}}
}

// DB 取（或首次打开）命名空间 ns 的库句柄，并执行 migrations（幂等 DDL）。
// 同 ns 复用同一 *sql.DB；migrations 仅在该 ns 首次打开时执行。
func (s *Store) DB(ns string, migrations []string) (*sql.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if db, ok := s.dbs[ns]; ok {
		return db, nil
	}
	// 确保数据目录存在（首次部署目录可能不存在；纯 Go sqlite 不会自建父目录）。
	if s.dir != "" {
		if err := os.MkdirAll(s.dir, 0o755); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", s.dir, err)
		}
	}
	path := filepath.Join(s.dir, ns+".db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	for _, ddl := range migrations {
		if _, err := db.Exec(ddl); err != nil {
			// ADD COLUMN 增量迁移在旧库上重复执行会报 "duplicate column name"，属幂等可忽略。
			if isDuplicateColumnErr(err) {
				continue
			}
			_ = db.Close()
			return nil, fmt.Errorf("migrate ns %q: %w", ns, err)
		}
	}
	s.dbs[ns] = db
	return db, nil
}

// isDuplicateColumnErr 判断是否为 "ALTER TABLE ADD COLUMN 列已存在" 错误。
// sqlite 报 "duplicate column name: X"，据此容忍幂等增列迁移。
func isDuplicateColumnErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate column")
}

// Close 关闭所有命名空间的库句柄。
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, db := range s.dbs {
		_ = db.Close()
	}
	s.dbs = map[string]*sql.DB{}
}
