package model

import (
	"github.com/QuantumNous/new-api/common"
)

// migrateTokenGroupToTokenDept renames the token_groups table to token_depts
// and the tokens.token_group_id column to tokens.dept_id.
// Safe to run multiple times — skips if already migrated.
func migrateTokenGroupToTokenDept() error {
	// Step 1: Rename table token_groups → token_depts (if old table exists)
	if DB.Migrator().HasTable("token_groups") && !DB.Migrator().HasTable("token_depts") {
		var renameSQL string
		if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
			renameSQL = `ALTER TABLE "token_groups" RENAME TO "token_depts"`
		} else {
			// MySQL and SQLite both support this syntax
			renameSQL = "ALTER TABLE `token_groups` RENAME TO `token_depts`"
		}
		if err := DB.Exec(renameSQL).Error; err != nil {
			return err
		}
	}

	// Step 2: Rename column tokens.token_group_id → tokens.dept_id (if old column exists)
	if DB.Migrator().HasColumn(&Token{}, "token_group_id") {
		var renameSQL string
		if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
			renameSQL = `ALTER TABLE "tokens" RENAME COLUMN "token_group_id" TO "dept_id"`
		} else if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			renameSQL = "ALTER TABLE `tokens` RENAME COLUMN `token_group_id` TO `dept_id`"
		} else {
			// MySQL
			renameSQL = "ALTER TABLE `tokens` CHANGE `token_group_id` `dept_id` int DEFAULT 0"
		}
		if err := DB.Exec(renameSQL).Error; err != nil {
			return err
		}
	}

	return nil
}
