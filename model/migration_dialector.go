package model

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
)

// Embed the concrete dialectors to customize schema reconciliation while
// retaining transaction/savepoint and other optional GORM interfaces.
type mysqlMigrationDialector struct{ mysql.Dialector }

func (d mysqlMigrationDialector) Migrator(db *gorm.DB) gorm.Migrator {
	return mysqlSchemaMigrator{d.Dialector.Migrator(db).(mysql.Migrator)}
}

type mysqlSchemaMigrator struct{ mysql.Migrator }

func (m mysqlSchemaMigrator) MigrateColumn(value any, field *schema.Field, column gorm.ColumnType) error {
	if !field.HasDefaultValue || !strings.EqualFold(column.DatabaseTypeName(), "decimal") {
		return m.Migrator.MigrateColumn(value, field, column)
	}
	stored, ok := column.DefaultValue()
	if !ok {
		return m.Migrator.MigrateColumn(value, field, column)
	}
	storedNumber, storedErr := decimal.NewFromString(stored)
	modelNumber, modelErr := decimal.NewFromString(field.DefaultValue)
	if storedErr != nil || modelErr != nil || !storedNumber.Equal(modelNumber) {
		return m.Migrator.MigrateColumn(value, field, column)
	}
	// MySQL pads decimal defaults (0 -> 0.000000). Skip only the equivalent
	// default comparison, retaining type/size/null checks. AlterColumn still
	// reads the original model, including its default.
	comparisonField := *field
	comparisonField.HasDefaultValue = false
	comparisonField.DefaultValue = ""
	comparisonField.DefaultValueInterface = nil
	return m.Migrator.MigrateColumn(value, &comparisonField, columnWithoutDefault{column})
}

type migrationColumnType interface{ gorm.ColumnType }

type columnWithoutDefault struct{ migrationColumnType }

func (columnWithoutDefault) DefaultValue() (string, bool) { return "", false }

type postgresMigrationDialector struct{ postgres.Dialector }

func (d postgresMigrationDialector) Migrator(db *gorm.DB) gorm.Migrator {
	return postgresSchemaMigrator{d.Dialector.Migrator(db).(postgres.Migrator)}
}

type postgresSchemaMigrator struct{ postgres.Migrator }

// Preserve the private PostgreSQL log-schema stability fix alongside the
// upstream MySQL, CHAR-length and uniqueness migration logic.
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

func (m postgresSchemaMigrator) GetTypeAliases(databaseTypeName string) []string {
	aliases := m.Migrator.GetTypeAliases(databaseTypeName)
	switch strings.ToLower(databaseTypeName) {
	case "float8":
		return append(append([]string(nil), aliases...), "double precision")
	case "float4":
		return append(append([]string(nil), aliases...), "real")
	}
	return aliases
}

func (m postgresSchemaMigrator) ColumnTypes(value interface{}) ([]gorm.ColumnType, error) {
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

var pgExplicitVarcharPattern = regexp.MustCompile(`^varchar\(([1-9][0-9]*)\)$`)

// GORM v1.25.12 can overwrite a previously detected length mismatch
// when an existing default matches the model default. Handle explicit
// varchar widening separately, without an explicit cast that could truncate
// values. Leave other types and narrowing to the existing migration policy.
func (m postgresSchemaMigrator) widenExplicitVarchar(value any, field *schema.Field, column gorm.ColumnType) (gorm.ColumnType, error) {
	if field.IgnoreMigration || field.PrimaryKey || !strings.EqualFold(column.DatabaseTypeName(), "varchar") {
		return column, nil
	}
	matches := pgExplicitVarcharPattern.FindStringSubmatch(strings.ToLower(string(field.DataType)))
	if len(matches) != 2 {
		return column, nil
	}
	targetLength, err := strconv.ParseInt(matches[1], 10, 32)
	if err != nil {
		return nil, fmt.Errorf("invalid varchar length for %s: %w", field.DBName, err)
	}
	currentLength, ok := column.Length()
	if !ok || currentLength <= 0 || currentLength >= targetLength {
		return column, nil
	}
	// The target is constructed only from the validated integer model length.
	targetType := fmt.Sprintf("varchar(%d)", targetLength)
	if err := m.RunWithValue(value, func(stmt *gorm.Statement) error {
		return m.DB.Exec("ALTER TABLE ? ALTER COLUMN ? TYPE ?", m.CurrentTable(stmt),
			clause.Column{Name: field.DBName}, clause.Expr{SQL: targetType}).Error
	}); err != nil {
		return nil, fmt.Errorf("widen varchar column %s: %w", field.DBName, err)
	}
	// Re-read metadata so the regular migrator can still check defaults,
	// nullability, constraints and comments without a stale length.
	columns, err := m.ColumnTypes(value)
	if err != nil {
		return nil, err
	}
	for _, updated := range columns {
		if updated.Name() == field.DBName {
			if length, ok := updated.Length(); ok && length == targetLength {
				return updated, nil
			}
			break
		}
	}
	return nil, fmt.Errorf("varchar column %s did not widen to %d", field.DBName, targetLength)
}

func (m postgresSchemaMigrator) MigrateColumn(value any, field *schema.Field, column gorm.ColumnType) error {
	column, err := m.widenExplicitVarchar(value, field, column)
	if err != nil {
		return err
	}
	if column.DatabaseTypeName() == "bpchar" && strings.HasPrefix(strings.ToLower(string(field.DataType)), "char(") {
		// PostgreSQL reports CHAR(n) as bpchar. Normalize the name, retaining
		// Length() so a real CHAR length change still triggers migration.
		column = charColumnType{column}
	}
	return m.Migrator.MigrateColumn(value, field, column)
}

// Older schemas and database imports can use a different constraint name from
// the current naming strategy. Resolve single-column uniqueness from the
// catalog instead of asking GORM to drop an inferred uni_<table>_<column>.
func (m postgresSchemaMigrator) MigrateColumnUnique(value any, field *schema.Field, column gorm.ColumnType) error {
	unique, ok := column.Unique()
	if !ok || field.PrimaryKey || !unique || field.Unique {
		return m.Migrator.MigrateColumnUnique(value, field, column)
	}
	return m.RunWithValue(value, func(stmt *gorm.Statement) error {
		schemaName, tableName := m.CurrentSchema(stmt, stmt.Table)
		return m.DB.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("LOCK TABLE ? IN ACCESS EXCLUSIVE MODE", m.CurrentTable(stmt)).Error; err != nil {
				return err
			}
			var constraints []string
			if err := tx.Raw(`
SELECT constraint_meta.conname
FROM pg_catalog.pg_constraint AS constraint_meta
JOIN pg_catalog.pg_class AS table_meta ON table_meta.oid = constraint_meta.conrelid
JOIN pg_catalog.pg_namespace AS schema_meta ON schema_meta.oid = table_meta.relnamespace
JOIN pg_catalog.pg_attribute AS attribute_meta
  ON attribute_meta.attrelid = table_meta.oid
 AND attribute_meta.attnum = constraint_meta.conkey[1]
WHERE schema_meta.nspname = ? AND table_meta.relname = ?
  AND constraint_meta.contype = 'u'
  AND cardinality(constraint_meta.conkey) = 1
  AND attribute_meta.attname = ?
ORDER BY constraint_meta.conname`, schemaName, tableName, field.DBName).Scan(&constraints).Error; err != nil {
				return err
			}
			for _, name := range constraints {
				if err := tx.Migrator().DropConstraint(value, name); err != nil {
					return fmt.Errorf("drop obsolete unique constraint %q on %s.%s: %w", name, stmt.Table, field.DBName, err)
				}
			}
			return nil
		})
	})
}

type charColumnType struct{ migrationColumnType }

func (charColumnType) DatabaseTypeName() string { return "char" }
