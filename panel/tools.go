//go:build tools

package main

// Blank imports to pin dependencies until they are used in source code.
// Remove this file once the monitor module imports these packages directly.
import (
	_ "github.com/jackc/pgx/v5"
	_ "github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite"
)
