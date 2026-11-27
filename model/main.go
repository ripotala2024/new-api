package model

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/clickhouse"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/migrator"
)

var commonGroupCol string
var commonKeyCol string
var commonTrueVal string
var commonFalseVal string

var logKeyCol string
var logGroupCol string

func InitCol() {
	// init common column names
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		commonGroupCol = `"group"`
		commonKeyCol = `"key"`
		commonTrueVal = "true"
		commonFalseVal = "false"
	} else {
		commonGroupCol = "`group`"
		commonKeyCol = "`key`"
		commonTrueVal = "1"
		commonFalseVal = "0"
	}
	switch common.LogDatabaseType() {
	case common.DatabaseTypePostgreSQL:
		logGroupCol = `"group"`
		logKeyCol = `"key"`
	default:
		logGroupCol = "`group`"
		logKeyCol = "`key`"
	}
}

var DB *gorm.DB

var LOG_DB *gorm.DB

func createRootAccountIfNeed() error {
	var user User
	//if user.Status != common.UserStatusEnabled {
	if err := DB.First(&user).Error; err != nil {
		common.SysLog("no user exists, create a root user for you: username is root, password is 123456")
		hashedPassword, err := common.Password2Hash("123456")
		if err != nil {
			return err
		}
		rootUser := User{
			Username:    "root",
			Password:    hashedPassword,
			Role:        common.RoleRootUser,
			Status:      common.UserStatusEnabled,
			DisplayName: "Root User",
			AccessToken: nil,
			Quota:       100000000,
		}
		DB.Create(&rootUser)
	}
	return nil
}

func CheckSetup() {
	setup := GetSetup()
	if setup == nil {
		// No setup record exists, check if we have a root user
		if RootUserExists() {
			common.SysLog("system is not initialized, but root user exists")
			// Create setup record
			newSetup := Setup{
				Version:       common.Version,
				InitializedAt: time.Now().Unix(),
			}
			err := DB.Create(&newSetup).Error
			if err != nil {
				common.SysLog("failed to create setup record: " + err.Error())
			}
			constant.Setup = true
		} else {
			common.SysLog("system is not initialized and no root user exists")
			constant.Setup = false
		}
	} else {
		// Setup record exists, system is initialized
		common.SysLog("system is already initialized at: " + time.Unix(setup.InitializedAt, 0).String())
		constant.Setup = true
	}
}

func isClickHouseDSN(dsn string) bool {
	return strings.HasPrefix(dsn, "clickhouse://") ||
		strings.HasPrefix(dsn, "tcp://") ||
		strings.HasPrefix(dsn, "http://") ||
		strings.HasPrefix(dsn, "https://")
}

func normalizeClickHouseDSN(dsn string) string {
	parsed, err := url.Parse(dsn)
	if err != nil || parsed.Scheme != "https" {
		return dsn
	}
	query := parsed.Query()
	if _, ok := query["secure"]; !ok {
		query.Set("secure", "true")
		parsed.RawQuery = query.Encode()
	}
	return parsed.String()
}

// postgresDialectorWithMigratorFixes 包装 gorm 的 postgres 方言，修复 gorm.io/driver/postgres@v1.5.2
// 在 PostgreSQL 自动迁移中的两处误判（每次启动重复生成锁表/清统计的 ALTER TABLE）：
//  1. GetTypeAliases：补齐 float8 -> double precision（及 float4 -> real），避免 pgx 返回 FLOAT8
//     时每次启动对 logs.frt_ms 执行锁表的 ALTER COLUMN ... TYPE double precision；
//  2. ColumnTypes：规范化空字符串默认值（如 ''::character varying / ''::text -> ""），避免驱动原有
//     正则因空串缺少 \b 词边界剥不掉类型后缀而误判默认值不一致，进而对 varchar(N) 列（如
//     logs.request_id / upstream_request_id）重复触发 ALTER COLUMN ... TYPE，清空 PG 列统计信息。
type postgresDialectorWithMigratorFixes struct {
	gorm.Dialector
}

type postgresMigratorWithFixes struct {
	postgres.Migrator
}

var pgQuotedDefaultTypeCastPattern = regexp.MustCompile(`^'(.*)'::[\w\s]+$`)

func normalizePGDefaultValue(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) >= 2 && strings.HasPrefix(trimmed, "(") && strings.HasSuffix(trimmed, ")") {
		trimmed = strings.TrimSpace(trimmed[1 : len(trimmed)-1])
	}
	if matches := pgQuotedDefaultTypeCastPattern.FindStringSubmatch(trimmed); len(matches) == 2 {
		return strings.ReplaceAll(matches[1], "''", "'")
	}
	return raw
}

func newPostgresDialector(cfg postgres.Config) gorm.Dialector {
	return postgresDialectorWithMigratorFixes{Dialector: postgres.New(cfg)}
}

func (d postgresDialectorWithMigratorFixes) Migrator(db *gorm.DB) gorm.Migrator {
	return postgresMigratorWithFixes{
		Migrator: d.Dialector.Migrator(db).(postgres.Migrator),
	}
}

func (m postgresMigratorWithFixes) GetTypeAliases(databaseTypeName string) []string {
	aliases := m.Migrator.GetTypeAliases(databaseTypeName)
	switch strings.ToLower(databaseTypeName) {
	case "float8":
		return append(append([]string(nil), aliases...), "double precision")
	case "float4":
		return append(append([]string(nil), aliases...), "real")
	}
	return aliases
}

func (m postgresMigratorWithFixes) ColumnTypes(value interface{}) ([]gorm.ColumnType, error) {
	colTypes, err := m.Migrator.ColumnTypes(value)
	if err != nil {
		return colTypes, err
	}
	for _, ct := range colTypes {
		if mct, ok := ct.(*migrator.ColumnType); ok && mct.DefaultValueValue.Valid {
			mct.DefaultValueValue.String = normalizePGDefaultValue(mct.DefaultValueValue.String)
		}
	}
	return colTypes, nil
}

func chooseDB(envName string, isLog bool) (*gorm.DB, common.DatabaseType, error) {
	defer func() {
		InitCol()
	}()
	dsn := os.Getenv(envName)
	if dsn != "" {
		if isClickHouseDSN(dsn) {
			if !isLog {
				return nil, "", fmt.Errorf("%s does not support ClickHouse; use SQLite, MySQL, or PostgreSQL for the primary database and LOG_SQL_DSN for ClickHouse logs", envName)
			}
			common.SysLog("using ClickHouse as log database")
			db, err := gorm.Open(clickhouse.Open(normalizeClickHouseDSN(dsn)), &gorm.Config{
				PrepareStmt: false,
			})
			return db, common.DatabaseTypeClickHouse, err
		}
		if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
			// Use PostgreSQL
			common.SysLog("using PostgreSQL as database")
			db, err := gorm.Open(newPostgresDialector(postgres.Config{
				DSN:                  dsn,
				PreferSimpleProtocol: true, // disables implicit prepared statement usage
			}), &gorm.Config{
				PrepareStmt: true, // precompile SQL
			})
			return db, common.DatabaseTypePostgreSQL, err
		}
		if strings.HasPrefix(dsn, "local") {
			common.SysLog("SQL_DSN not set, using SQLite as database")
			db, err := gorm.Open(sqlite.Open(common.SQLitePath), &gorm.Config{
				PrepareStmt: true, // precompile SQL
			})
			return db, common.DatabaseTypeSQLite, err
		}
		// Use MySQL
		common.SysLog("using MySQL as database")
		// check parseTime
		if !strings.Contains(dsn, "parseTime") {
			if strings.Contains(dsn, "?") {
				dsn += "&parseTime=true"
			} else {
				dsn += "?parseTime=true"
			}
		}
		db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{
			PrepareStmt: true, // precompile SQL
		})
		return db, common.DatabaseTypeMySQL, err
	}
	// Use SQLite
	common.SysLog("SQL_DSN not set, using SQLite as database")
	db, err := gorm.Open(sqlite.Open(common.SQLitePath), &gorm.Config{
		PrepareStmt: true, // precompile SQL
	})
	return db, common.DatabaseTypeSQLite, err
}

func InitDB() (err error) {
	db, dbType, err := chooseDB("SQL_DSN", false)
	if err == nil {
		common.SetMainDatabaseType(dbType)
		if os.Getenv("LOG_SQL_DSN") == "" {
			common.SetLogDatabaseType(dbType)
		}
		InitCol()
		if common.DebugEnabled {
			db = db.Debug()
		}
		DB = db
		// MySQL charset/collation startup check: ensure Chinese-capable charset
		if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
			if err := checkMySQLChineseSupport(DB); err != nil {
				panic(err)
			}
		}
		sqlDB, err := DB.DB()
		if err != nil {
			return err
		}
		sqlDB.SetMaxIdleConns(common.GetEnvOrDefault("SQL_MAX_IDLE_CONNS", 100))
		sqlDB.SetMaxOpenConns(common.GetEnvOrDefault("SQL_MAX_OPEN_CONNS", 1000))
		sqlDB.SetConnMaxLifetime(time.Second * time.Duration(common.GetEnvOrDefault("SQL_MAX_LIFETIME", 60)))

		if !common.IsMasterNode {
			return nil
		}
		if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
			//_, _ = sqlDB.Exec("ALTER TABLE channels MODIFY model_mapping TEXT;") // TODO: delete this line when most users have upgraded
		}
		common.SysLog("database migration started")
		err = migrateDB()
		return err
	} else {
		common.FatalLog(err)
	}
	return err
}

func InitLogDB() (err error) {
	if os.Getenv("LOG_SQL_DSN") == "" {
		LOG_DB = DB
		common.SetLogDatabaseType(common.MainDatabaseType())
		InitCol()
		return
	}
	db, dbType, err := chooseDB("LOG_SQL_DSN", true)
	if err == nil {
		common.SetLogDatabaseType(dbType)
		InitCol()
		if common.DebugEnabled {
			db = db.Debug()
		}
		LOG_DB = db
		// If log DB is MySQL, also ensure Chinese-capable charset
		if common.UsingLogDatabase(common.DatabaseTypeMySQL) {
			if err := checkMySQLChineseSupport(LOG_DB); err != nil {
				panic(err)
			}
		}
		sqlDB, err := LOG_DB.DB()
		if err != nil {
			return err
		}
		sqlDB.SetMaxIdleConns(common.GetEnvOrDefault("SQL_MAX_IDLE_CONNS", 100))
		sqlDB.SetMaxOpenConns(common.GetEnvOrDefault("SQL_MAX_OPEN_CONNS", 1000))
		sqlDB.SetConnMaxLifetime(time.Second * time.Duration(common.GetEnvOrDefault("SQL_MAX_LIFETIME", 60)))

		if !common.IsMasterNode {
			return nil
		}
		common.SysLog("database migration started")
		err = migrateLOGDB()
		return err
	} else {
		common.FatalLog(err)
	}
	return err
}

func migrateDB() error {
	// Migrate price_amount column from float/double to decimal for existing tables
	migrateSubscriptionPlanPriceAmount()
	// Migrate model_limits column from varchar to text for existing tables
	if err := migrateTokenModelLimitsToText(); err != nil {
		return err
	}
	// Migrate token_groups → token_depts, token_group_id → dept_id
	if err := migrateTokenGroupToTokenDept(); err != nil {
		return err
	}
	// Recalc all token dept used quotas on startup
	if err := RecalcAllTokenDeptUsedQuotas(); err != nil {
		common.SysLog("failed to recalc all token dept used quotas: " + err.Error())
	}

	err := DB.AutoMigrate(
		&Channel{},
		&Token{},
		&User{},
		&PasskeyCredential{},
		&Option{},
		&Redemption{},
		&Ability{},
		&Log{},
		&UsageReconciliation{},
		&LoginLog{},
		&Midjourney{},
		&TopUp{},
		&QuotaData{},
		&Task{},
		&Model{},
		&Vendor{},
		&PrefillGroup{},
		&Setup{},
		&TwoFA{},
		&TwoFABackupCode{},
		&Checkin{},
		&SubscriptionOrder{},
		&UserSubscription{},
		&SubscriptionPreConsumeRecord{},
		&CustomOAuthProvider{},
		&UserOAuthBinding{},
		&TokenDept{},
		&PerfMetric{},
		&SqlTemplate{},
		&SqlExecLog{},
		&SystemInstance{},
		&SystemTask{},
		&SystemTaskLock{},
		&BillExport{},
		&BillLogCoverage{},
		&CasbinRule{},
		&AuthzRole{},
	)
	if err != nil {
		return err
	}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		if err := ensureSubscriptionPlanTableSQLite(); err != nil {
			return err
		}
	} else {
		if err := DB.AutoMigrate(&SubscriptionPlan{}); err != nil {
			return err
		}
	}
	// 补齐令牌 groups 首位，建立 group == groups[0] 不变式
	// 必须在 AutoMigrate 之后：groups 列可能是本次迁移才建的
	if err := migrateTokenGroupsFirstGroup(); err != nil {
		return err
	}
	// 清理令牌中已不存在的分组名（改名残留 / 早期删除未级联 / 旁路写入）
	// 必须在 migrateTokenGroupsFirstGroup 之后：先建立首位不变式再按全集过滤
	if err := migrateCleanupTokenGroupResidue(); err != nil {
		return err
	}
	// 首发 SQL 模板预置（OnConflict DoNothing，不覆盖手改）
	if err := SeedSqlTemplates(); err != nil {
		common.SysLog("sql_template seed failed: " + err.Error())
	}
	return nil
}

func migrateDBFast() error {

	var wg sync.WaitGroup

	migrations := []struct {
		model interface{}
		name  string
	}{
		{&Channel{}, "Channel"},
		{&Token{}, "Token"},
		{&User{}, "User"},
		{&PasskeyCredential{}, "PasskeyCredential"},
		{&Option{}, "Option"},
		{&Redemption{}, "Redemption"},
		{&Ability{}, "Ability"},
		{&Log{}, "Log"},
		{&UsageReconciliation{}, "UsageReconciliation"},
		{&LoginLog{}, "LoginLog"},
		{&Midjourney{}, "Midjourney"},
		{&TopUp{}, "TopUp"},
		{&QuotaData{}, "QuotaData"},
		{&Task{}, "Task"},
		{&Model{}, "Model"},
		{&Vendor{}, "Vendor"},
		{&PrefillGroup{}, "PrefillGroup"},
		{&Setup{}, "Setup"},
		{&TwoFA{}, "TwoFA"},
		{&TwoFABackupCode{}, "TwoFABackupCode"},
		{&Checkin{}, "Checkin"},
		{&SubscriptionOrder{}, "SubscriptionOrder"},
		{&UserSubscription{}, "UserSubscription"},
		{&SubscriptionPreConsumeRecord{}, "SubscriptionPreConsumeRecord"},
		{&CustomOAuthProvider{}, "CustomOAuthProvider"},
		{&UserOAuthBinding{}, "UserOAuthBinding"},
		{&TokenDept{}, "TokenDept"},
		{&PerfMetric{}, "PerfMetric"},
		{&SystemInstance{}, "SystemInstance"},
		{&SystemTask{}, "SystemTask"},
		{&SystemTaskLock{}, "SystemTaskLock"},
	}
	// 动态计算migration数量，确保errChan缓冲区足够大
	errChan := make(chan error, len(migrations))

	for _, m := range migrations {
		wg.Add(1)
		go func(model interface{}, name string) {
			defer wg.Done()
			if err := DB.AutoMigrate(model); err != nil {
				errChan <- fmt.Errorf("failed to migrate %s: %v", name, err)
			}
		}(m.model, m.name)
	}

	// Wait for all migrations to complete
	wg.Wait()
	close(errChan)

	// Check for any errors
	for err := range errChan {
		if err != nil {
			return err
		}
	}
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		if err := ensureSubscriptionPlanTableSQLite(); err != nil {
			return err
		}
	} else {
		if err := DB.AutoMigrate(&SubscriptionPlan{}); err != nil {
			return err
		}
	}
	common.SysLog("database migrated")
	return nil
}

func migrateLOGDB() error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return migrateClickHouseLogDB()
	}
	if err := LOG_DB.AutoMigrate(&Log{}); err != nil {
		return err
	}
	return LOG_DB.AutoMigrate(&LoginLog{})
}

func migrateClickHouseLogDB() error {
	ttlDays := clickHouseLogTTLDays()
	if err := LOG_DB.Exec(clickHouseLogCreateTableSQL(ttlDays)).Error; err != nil {
		return err
	}
	// 升级路径：建表语句只对新库生效，已存在的 logs 表需显式补列，
	// 否则 GORM 全字段插入会因 unknown column frt_ms / stream_error 失败。
	if err := LOG_DB.Exec("ALTER TABLE logs ADD COLUMN IF NOT EXISTS frt_ms Nullable(Float64)").Error; err != nil {
		return err
	}
	if err := LOG_DB.Exec("ALTER TABLE logs ADD COLUMN IF NOT EXISTS stream_error Nullable(Bool)").Error; err != nil {
		return err
	}
	if err := LOG_DB.Exec("ALTER TABLE logs ADD COLUMN IF NOT EXISTS usage_backfill_status String DEFAULT ''").Error; err != nil {
		return err
	}
	return syncClickHouseLogTTL(ttlDays)
}

func clickHouseLogTTLDays() int {
	ttlDays := common.GetEnvOrDefault("LOG_SQL_CLICKHOUSE_TTL_DAYS", 0)
	if ttlDays < 0 {
		return 0
	}
	return ttlDays
}

func clickHouseLogTTLExpression(ttlDays int) string {
	if ttlDays <= 0 {
		return ""
	}
	return fmt.Sprintf("toDateTime(created_at) + INTERVAL %d DAY DELETE", ttlDays)
}

func clickHouseLogTTLClause(ttlDays int) string {
	expression := clickHouseLogTTLExpression(ttlDays)
	if expression == "" {
		return ""
	}
	return "\nTTL " + expression
}

func clickHouseLogCreateTableSQL(ttlDays int) string {
	return fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS logs (
	id Int64 DEFAULT 0,
	user_id Int32 DEFAULT 0,
	created_at Int64 DEFAULT 0,
	type Int32 DEFAULT 0,
	content String DEFAULT '',
	username String DEFAULT '',
	token_name String DEFAULT '',
	model_name String DEFAULT '',
	quota Int32 DEFAULT 0,
	prompt_tokens Int32 DEFAULT 0,
	completion_tokens Int32 DEFAULT 0,
	use_time Int32 DEFAULT 0,
	is_stream UInt8 DEFAULT 0,
	channel_id Int32 DEFAULT 0,
	token_id Int32 DEFAULT 0,
	`+"`group`"+` String DEFAULT '',
	ip String DEFAULT '',
	request_id String DEFAULT '',
	upstream_request_id String DEFAULT '',
	other String DEFAULT '',
	frt_ms Nullable(Float64),
	stream_error Nullable(Bool),
	usage_backfill_status String DEFAULT ''
)
ENGINE = MergeTree()
PARTITION BY toYYYYMM(toDateTime(created_at))
ORDER BY (created_at, request_id)%s`, clickHouseLogTTLClause(ttlDays))
}

func syncClickHouseLogTTL(ttlDays int) error {
	expression := clickHouseLogTTLExpression(ttlDays)
	if expression != "" {
		return LOG_DB.Exec("ALTER TABLE logs MODIFY TTL " + expression).Error
	}

	hasTTL, err := clickHouseLogTableHasTTL()
	if err != nil {
		return err
	}
	if !hasTTL {
		return nil
	}
	return LOG_DB.Exec("ALTER TABLE logs REMOVE TTL").Error
}

func clickHouseLogTableHasTTL() (bool, error) {
	var createTableSQL string
	if err := LOG_DB.Raw("SHOW CREATE TABLE logs").Scan(&createTableSQL).Error; err != nil {
		return false, err
	}
	return clickHouseCreateTableHasTTL(createTableSQL), nil
}

func clickHouseCreateTableHasTTL(createTableSQL string) bool {
	upperSQL := strings.ToUpper(createTableSQL)
	return strings.Contains(upperSQL, "\nTTL ") || strings.Contains(upperSQL, " TTL ")
}

type sqliteColumnDef struct {
	Name string
	DDL  string
}

func ensureSubscriptionPlanTableSQLite() error {
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return nil
	}
	tableName := "subscription_plans"
	if !DB.Migrator().HasTable(tableName) {
		createSQL := `CREATE TABLE ` + "`" + tableName + "`" + ` (
` + "`id`" + ` integer,
` + "`title`" + ` varchar(128) NOT NULL,
` + "`subtitle`" + ` varchar(255) DEFAULT '',
` + "`price_amount`" + ` decimal(10,6) NOT NULL,
` + "`currency`" + ` varchar(8) NOT NULL DEFAULT 'USD',
` + "`duration_unit`" + ` varchar(16) NOT NULL DEFAULT 'month',
` + "`duration_value`" + ` integer NOT NULL DEFAULT 1,
` + "`custom_seconds`" + ` bigint NOT NULL DEFAULT 0,
` + "`enabled`" + ` numeric DEFAULT 1,
` + "`sort_order`" + ` integer DEFAULT 0,
` + "`allow_balance_pay`" + ` numeric DEFAULT 1,
` + "`allow_wallet_overflow`" + ` numeric DEFAULT 1,
` + "`stripe_price_id`" + ` varchar(128) DEFAULT '',
` + "`creem_product_id`" + ` varchar(128) DEFAULT '',
` + "`waffo_pancake_product_id`" + ` varchar(128) DEFAULT '',
` + "`max_purchase_per_user`" + ` integer DEFAULT 0,
` + "`upgrade_group`" + ` varchar(64) DEFAULT '',
` + "`downgrade_group`" + ` varchar(64) DEFAULT '',
` + "`total_amount`" + ` bigint NOT NULL DEFAULT 0,
` + "`quota_reset_period`" + ` varchar(16) DEFAULT 'never',
` + "`quota_reset_custom_seconds`" + ` bigint DEFAULT 0,
` + "`created_at`" + ` bigint,
` + "`updated_at`" + ` bigint,
PRIMARY KEY (` + "`id`" + `)
)`
		return DB.Exec(createSQL).Error
	}
	var cols []struct {
		Name string `gorm:"column:name"`
	}
	if err := DB.Raw("PRAGMA table_info(`" + tableName + "`)").Scan(&cols).Error; err != nil {
		return err
	}
	existing := make(map[string]struct{}, len(cols))
	for _, c := range cols {
		existing[c.Name] = struct{}{}
	}
	required := []sqliteColumnDef{
		{Name: "title", DDL: "`title` varchar(128) NOT NULL"},
		{Name: "subtitle", DDL: "`subtitle` varchar(255) DEFAULT ''"},
		{Name: "price_amount", DDL: "`price_amount` decimal(10,6) NOT NULL"},
		{Name: "currency", DDL: "`currency` varchar(8) NOT NULL DEFAULT 'USD'"},
		{Name: "duration_unit", DDL: "`duration_unit` varchar(16) NOT NULL DEFAULT 'month'"},
		{Name: "duration_value", DDL: "`duration_value` integer NOT NULL DEFAULT 1"},
		{Name: "custom_seconds", DDL: "`custom_seconds` bigint NOT NULL DEFAULT 0"},
		{Name: "enabled", DDL: "`enabled` numeric DEFAULT 1"},
		{Name: "sort_order", DDL: "`sort_order` integer DEFAULT 0"},
		{Name: "allow_balance_pay", DDL: "`allow_balance_pay` numeric DEFAULT 1"},
		{Name: "allow_wallet_overflow", DDL: "`allow_wallet_overflow` numeric DEFAULT 1"},
		{Name: "stripe_price_id", DDL: "`stripe_price_id` varchar(128) DEFAULT ''"},
		{Name: "creem_product_id", DDL: "`creem_product_id` varchar(128) DEFAULT ''"},
		{Name: "waffo_pancake_product_id", DDL: "`waffo_pancake_product_id` varchar(128) DEFAULT ''"},
		{Name: "max_purchase_per_user", DDL: "`max_purchase_per_user` integer DEFAULT 0"},
		{Name: "upgrade_group", DDL: "`upgrade_group` varchar(64) DEFAULT ''"},
		{Name: "downgrade_group", DDL: "`downgrade_group` varchar(64) DEFAULT ''"},
		{Name: "total_amount", DDL: "`total_amount` bigint NOT NULL DEFAULT 0"},
		{Name: "quota_reset_period", DDL: "`quota_reset_period` varchar(16) DEFAULT 'never'"},
		{Name: "quota_reset_custom_seconds", DDL: "`quota_reset_custom_seconds` bigint DEFAULT 0"},
		{Name: "created_at", DDL: "`created_at` bigint"},
		{Name: "updated_at", DDL: "`updated_at` bigint"},
	}
	for _, col := range required {
		if _, ok := existing[col.Name]; ok {
			continue
		}
		if err := DB.Exec("ALTER TABLE `" + tableName + "` ADD COLUMN " + col.DDL).Error; err != nil {
			return err
		}
	}
	return nil
}

// migrateTokenModelLimitsToText migrates model_limits column from varchar(1024) to text
// This is safe to run multiple times - it checks the column type first
func migrateTokenModelLimitsToText() error {
	// SQLite uses type affinity, so TEXT and VARCHAR are effectively the same — no migration needed
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return nil
	}

	tableName := "tokens"
	columnName := "model_limits"

	if !DB.Migrator().HasTable(tableName) {
		return nil
	}

	if !DB.Migrator().HasColumn(&Token{}, columnName) {
		return nil
	}

	var alterSQL string
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		var dataType string
		if err := DB.Raw(`SELECT data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&dataType).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to query metadata for %s.%s: %v", tableName, columnName, err))
		} else if dataType == "text" {
			return nil
		}
		alterSQL = fmt.Sprintf(`ALTER TABLE %s ALTER COLUMN %s TYPE text`, tableName, columnName)
	} else if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
		var columnType string
		if err := DB.Raw(`SELECT COLUMN_TYPE FROM information_schema.columns
				WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&columnType).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to query metadata for %s.%s: %v", tableName, columnName, err))
		} else if strings.ToLower(columnType) == "text" {
			return nil
		}
		alterSQL = fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s text", tableName, columnName)
	} else {
		return nil
	}

	if alterSQL != "" {
		if err := DB.Exec(alterSQL).Error; err != nil {
			return fmt.Errorf("failed to migrate %s.%s to text: %w", tableName, columnName, err)
		}
		common.SysLog(fmt.Sprintf("Successfully migrated %s.%s to text", tableName, columnName))
	}
	return nil
}

// migrateTokenGroupsFirstGroup 补齐令牌 groups 首位，建立 group == groups[0] 不变式。
//
// 存量数据的 groups 多为空串（从未启用多分组），归一化后变为 [group]，
// 使全量令牌统一带上首位，为多分组路由提供一致的候选队列来源。
//
// 幂等：仅改写不满足不变式的行，重复运行无副作用。
// 并发：调用方 migrateDB 前置了 IsMasterNode 判断，仅主节点执行，无需加锁。
// 缓存：运行在 InitDB 阶段，此时 Redis 中尚无 token 缓存（按 key 懒加载），无需刷缓存。
func migrateTokenGroupsFirstGroup() error {
	if !DB.Migrator().HasTable(&Token{}) {
		return nil
	}
	if !DB.Migrator().HasColumn(&Token{}, "groups") {
		return nil
	}

	const batchSize = 500
	lastId := 0
	updated := 0
	for {
		var tokens []Token
		// 按 id 游标分页：改写过程中 Offset 会因行序变化漏行
		if err := DB.Where("id > ?", lastId).
			Order("id asc").Limit(batchSize).Find(&tokens).Error; err != nil {
			return fmt.Errorf("failed to scan tokens for groups migration: %w", err)
		}
		if len(tokens) == 0 {
			break
		}
		for i := range tokens {
			lastId = tokens[i].Id
			originGroup, originGroups := tokens[i].Group, tokens[i].Groups
			tokens[i].NormalizeGroups()
			if tokens[i].Group == originGroup && tokens[i].Groups == originGroups {
				continue
			}
			// 用 map 而非结构体：归一化可能产生空串（规则 4），结构体形式的 Updates 会跳过零值
			if err := DB.Model(&Token{}).Where("id = ?", tokens[i].Id).
				Updates(map[string]interface{}{
					"group":  tokens[i].Group,
					"groups": tokens[i].Groups,
				}).Error; err != nil {
				return fmt.Errorf("failed to normalize groups for token %d: %w", tokens[i].Id, err)
			}
			updated++
		}
		if len(tokens) < batchSize {
			break
		}
	}

	if updated > 0 {
		common.SysLog(fmt.Sprintf("normalized token groups for %d rows", updated))
	}
	return nil
}

// loadKnownGroupNamesFromDB 从 option 表直读 GroupRatio，返回系统当前存在的分组名集合。
//
// Why 不用 ratio_setting.ContainsGroupRatio：本函数运行在 InitDB 阶段，而
// model.InitOptionMap() 在 main.go 中是 InitDB 之后才调用的，此刻内存里的
// GroupRatio 仍是代码内置默认值（仅 default / vip）。若用它判断存在性，
// 所有自定义分组都会被误判为失效并被清空——这是数据损坏级别的后果。
//
// 返回空集合（nil, false）表示无法可靠判定（option 缺失或 JSON 损坏），
// 调用方必须据此跳过清理，绝不可按「全部失效」处理。
func loadKnownGroupNamesFromDB() (map[string]bool, bool) {
	if !DB.Migrator().HasTable(&Option{}) {
		return nil, false
	}
	var opt Option
	err := DB.Where(commonKeyCol+" = ?", "GroupRatio").First(&opt).Error
	if err != nil {
		// 记录不存在：全新部署，尚未配置分组倍率，无存量令牌需要清理
		return nil, false
	}
	if strings.TrimSpace(opt.Value) == "" {
		return nil, false
	}
	parsed := make(map[string]any)
	if err := common.Unmarshal([]byte(opt.Value), &parsed); err != nil {
		common.SysLog("skip token group residue cleanup: GroupRatio is not valid JSON: " + err.Error())
		return nil, false
	}
	if len(parsed) == 0 {
		return nil, false
	}
	known := make(map[string]bool, len(parsed)+1)
	for name := range parsed {
		known[name] = true
	}
	// auto 是多分组路由的特殊标记，不出现在 GroupRatio 中但是合法的令牌分组值
	known["auto"] = true
	return known, true
}

// migrateCleanupTokenGroupResidue 清理令牌中已不存在的分组名。
//
// 残留来源不限一种：分组改名曾因 group 列未同步而把旧名塞回 groups 首位
// （见 service.applyGroupRenameToToken 的注释）、早期版本删除分组时没有级联、
// 以及直接改库等旁路写入。无论来源，残留的失效分组名都会让后续编辑令牌在
// validateTokenGroups 报「无权将令牌分配到分组 X」，并在 relay 侧被
// middleware/auth.go 拒绝。
//
// 清理后由 NormalizeGroups 重建「group == groups[0]」不变式：剩余分组自动顶替
// 首位，令牌继续可用；全部失效时置空，退化为与新建令牌一致的无分组态
// （跟随所属用户默认分组，令牌列表页会亮起「请设置可用分组」提示）。
//
// 幂等：仅改写确有残留的行。
// 并发：调用方 migrateDB 前置了 IsMasterNode 判断，仅主节点执行。
// 安全：无法可靠判定分组全集时整体跳过，不做任何改写。
func migrateCleanupTokenGroupResidue() error {
	if !DB.Migrator().HasTable(&Token{}) {
		return nil
	}
	if !DB.Migrator().HasColumn(&Token{}, "groups") {
		return nil
	}
	known, ok := loadKnownGroupNamesFromDB()
	if !ok {
		return nil
	}

	const batchSize = 500
	lastId := 0
	updated := 0
	clearedAll := 0
	for {
		var tokens []Token
		// 按 id 游标分页：改写过程中 Offset 会因行序变化漏行
		if err := DB.Where("id > ?", lastId).
			Order("id asc").Limit(batchSize).Find(&tokens).Error; err != nil {
			return fmt.Errorf("failed to scan tokens for group residue cleanup: %w", err)
		}
		if len(tokens) == 0 {
			break
		}
		for i := range tokens {
			token := &tokens[i]
			lastId = token.Id
			originGroup, originGroups := token.Group, token.Groups

			changed, err := stripUnknownTokenGroups(token, known)
			if err != nil {
				return fmt.Errorf("failed to clean group residue for token %d: %w", token.Id, err)
			}
			if !changed {
				continue
			}
			if token.Group == "" && token.Groups == "" {
				clearedAll++
			}
			if token.Group == originGroup && token.Groups == originGroups {
				continue
			}
			// 用 map 而非结构体：清理可能产生空串，结构体形式的 Updates 会跳过零值
			if err := DB.Model(&Token{}).Where("id = ?", token.Id).
				Updates(map[string]interface{}{
					"group":  token.Group,
					"groups": token.Groups,
				}).Error; err != nil {
				return fmt.Errorf("failed to clean group residue for token %d: %w", token.Id, err)
			}
			updated++
		}
		if len(tokens) < batchSize {
			break
		}
	}

	if updated > 0 {
		common.SysLog(fmt.Sprintf(
			"cleaned stale group names from %d tokens (%d left with no group, now following owner's default group)",
			updated, clearedAll))
	}
	return nil
}

// stripUnknownTokenGroups 剔除令牌分组中不在 known 集合内的名字，并重建
// 「Groups[0] == Group」不变式。仅改内存字段，返回是否发生变更。
//
// 全部失效时置空：无分组是合法态，等同于新建令牌的默认状态，运行时跟随
// 所属用户的默认分组（middleware/auth.go 对空值直接跳过可用性校验）。
func stripUnknownTokenGroups(token *Token, known map[string]bool) (bool, error) {
	// group 列未被 groups 吸纳时视作首位，与 NormalizeGroups 规则 1 一致
	ordered := token.GetGroupsList()
	if token.Group != "" {
		found := false
		for _, g := range ordered {
			if g == token.Group {
				found = true
				break
			}
		}
		if !found {
			ordered = append([]string{token.Group}, ordered...)
		}
	}

	kept := make([]string, 0, len(ordered))
	for _, g := range ordered {
		if g == "" || !known[g] {
			continue
		}
		kept = append(kept, g)
	}
	if len(kept) == len(ordered) {
		return false, nil
	}

	if len(kept) == 0 {
		token.Group = ""
		token.Groups = ""
		return true, nil
	}
	encoded, err := common.Marshal(kept)
	if err != nil {
		return false, err
	}
	token.Group = kept[0]
	token.Groups = string(encoded)
	token.NormalizeGroups()
	return true, nil
}

// migrateSubscriptionPlanPriceAmount migrates price_amount column from float/double to decimal(10,6)
// This is safe to run multiple times - it checks the column type first
func migrateSubscriptionPlanPriceAmount() {
	// SQLite doesn't support ALTER COLUMN, and its type affinity handles this automatically
	// Skip early to avoid GORM parsing the existing table DDL which may cause issues
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return
	}

	tableName := "subscription_plans"
	columnName := "price_amount"

	// Check if table exists first
	if !DB.Migrator().HasTable(tableName) {
		return
	}

	// Check if column exists
	if !DB.Migrator().HasColumn(&SubscriptionPlan{}, columnName) {
		return
	}

	var alterSQL string
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		// PostgreSQL: Check if already decimal/numeric
		var dataType string
		if err := DB.Raw(`SELECT data_type FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&dataType).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to query metadata for %s.%s: %v", tableName, columnName, err))
		} else if dataType == "numeric" {
			return // Already decimal/numeric
		}
		alterSQL = fmt.Sprintf(`ALTER TABLE %s ALTER COLUMN %s TYPE decimal(10,6) USING %s::decimal(10,6)`,
			tableName, columnName, columnName)
	} else if common.UsingMainDatabase(common.DatabaseTypeMySQL) {
		// MySQL: Check if already decimal
		var columnType string
		if err := DB.Raw(`SELECT COLUMN_TYPE FROM information_schema.columns
				WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
			tableName, columnName).Scan(&columnType).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to query metadata for %s.%s: %v", tableName, columnName, err))
		} else if strings.HasPrefix(strings.ToLower(columnType), "decimal") {
			return // Already decimal
		}
		alterSQL = fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s decimal(10,6) NOT NULL DEFAULT 0",
			tableName, columnName)
	} else {
		return
	}

	if alterSQL != "" {
		if err := DB.Exec(alterSQL).Error; err != nil {
			common.SysLog(fmt.Sprintf("Warning: failed to migrate %s.%s to decimal: %v", tableName, columnName, err))
		} else {
			common.SysLog(fmt.Sprintf("Successfully migrated %s.%s to decimal(10,6)", tableName, columnName))
		}
	}
}

func closeDB(db *gorm.DB) error {
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	err = sqlDB.Close()
	return err
}

func CloseDB() error {
	if LOG_DB != DB {
		err := closeDB(LOG_DB)
		if err != nil {
			return err
		}
	}
	return closeDB(DB)
}

// checkMySQLChineseSupport ensures the MySQL connection and current schema
// default charset/collation can store Chinese characters. It allows common
// Chinese-capable charsets (utf8mb4, utf8, gbk, big5, gb18030) and panics otherwise.
func checkMySQLChineseSupport(db *gorm.DB) error {
	// 仅检测：当前库默认字符集/排序规则 + 各表的排序规则（隐含字符集）

	// Read current schema defaults
	var schemaCharset, schemaCollation string
	err := db.Raw("SELECT DEFAULT_CHARACTER_SET_NAME, DEFAULT_COLLATION_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = DATABASE()").Row().Scan(&schemaCharset, &schemaCollation)
	if err != nil {
		return fmt.Errorf("读取当前库默认字符集/排序规则失败 / Failed to read schema default charset/collation: %v", err)
	}

	toLower := func(s string) string { return strings.ToLower(s) }
	// Allowed charsets that can store Chinese text
	allowedCharsets := map[string]string{
		"utf8mb4": "utf8mb4_",
		"utf8":    "utf8_",
		"gbk":     "gbk_",
		"big5":    "big5_",
		"gb18030": "gb18030_",
	}
	isChineseCapable := func(cs, cl string) bool {
		csLower := toLower(cs)
		clLower := toLower(cl)
		if prefix, ok := allowedCharsets[csLower]; ok {
			if clLower == "" {
				return true
			}
			return strings.HasPrefix(clLower, prefix)
		}
		// 如果仅提供了排序规则，尝试按排序规则前缀判断
		for _, prefix := range allowedCharsets {
			if strings.HasPrefix(clLower, prefix) {
				return true
			}
		}
		return false
	}

	// 1) 当前库默认值必须支持中文
	if !isChineseCapable(schemaCharset, schemaCollation) {
		return fmt.Errorf("当前库默认字符集/排序规则不支持中文：schema(%s/%s)。请将库设置为 utf8mb4/utf8/gbk/big5/gb18030 / Schema default charset/collation is not Chinese-capable: schema(%s/%s). Please set to utf8mb4/utf8/gbk/big5/gb18030",
			schemaCharset, schemaCollation, schemaCharset, schemaCollation)
	}

	// 2) 所有物理表的排序规则（隐含字符集）必须支持中文
	type tableInfo struct {
		Name      string
		Collation *string
	}
	var tables []tableInfo
	if err := db.Raw("SELECT TABLE_NAME, TABLE_COLLATION FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE'").Scan(&tables).Error; err != nil {
		return fmt.Errorf("读取表排序规则失败 / Failed to read table collations: %v", err)
	}

	var badTables []string
	for _, t := range tables {
		// NULL 或空表示继承库默认设置，已在上面校验库默认，视为通过
		if t.Collation == nil || *t.Collation == "" {
			continue
		}
		cl := *t.Collation
		// 仅凭排序规则判断是否中文可用
		ok := false
		lower := strings.ToLower(cl)
		for _, prefix := range allowedCharsets {
			if strings.HasPrefix(lower, prefix) {
				ok = true
				break
			}
		}
		if !ok {
			badTables = append(badTables, fmt.Sprintf("%s(%s)", t.Name, cl))
		}
	}

	if len(badTables) > 0 {
		// 限制输出数量以避免日志过长
		maxShow := 20
		shown := badTables
		if len(shown) > maxShow {
			shown = shown[:maxShow]
		}
		return fmt.Errorf(
			"存在不支持中文的表，请修复其排序规则/字符集。示例（最多展示 %d 项）：%v / Found tables not Chinese-capable. Please fix their collation/charset. Examples (showing up to %d): %v",
			maxShow, shown, maxShow, shown,
		)
	}
	return nil
}

var (
	lastPingTime time.Time
	pingMutex    sync.Mutex
)

func PingDB() error {
	pingMutex.Lock()
	defer pingMutex.Unlock()

	if time.Since(lastPingTime) < time.Second*10 {
		return nil
	}

	sqlDB, err := DB.DB()
	if err != nil {
		log.Printf("Error getting sql.DB from GORM: %v", err)
		return err
	}

	err = sqlDB.Ping()
	if err != nil {
		log.Printf("Error pinging DB: %v", err)
		return err
	}

	lastPingTime = time.Now()
	common.SysLog("Database pinged successfully")
	return nil
}

// GetGroupCol 返回当前数据库下用于 "group" 列的安全引用形式（PG: "group"，MySQL/SQLite: `group`）。
// 服务层在写涉及 group 列的 raw SQL 或 GORM Where 表达式时使用。
func GetGroupCol() string {
	return commonGroupCol
}

// GetKeyCol 返回当前数据库下用于 "key" 列的安全引用形式（PG: "key"，MySQL/SQLite: `key`）。
// 服务层在写涉及 key 列的 raw SQL 或 GORM Where 表达式时使用。
func GetKeyCol() string {
	return commonKeyCol
}
