package schemaassert

import (
	"reflect"
	"sort"
	"strings"
	"time"

	gormschema "gorm.io/gorm/schema"
)

// ns 全局 NamingStrategy 实例；CamelCase → snake_case 列名归一化复用 GORM 自身实现，
// 避免自己写 HTTPCode → http_code 边界 case 与主站行为不一致。
var ns = gormschema.NamingStrategy{}

// SpecFromGormModel 把主站 GORM model 类型反射成 PG dialect 的 TableSpec。
// 参数 model 必须是 struct 实例（如 model.Channel{}），不接受指针。
//
// PG 类型映射规则（基于 new-api-dev-pg 实测，统一 GORM PG 默认建表行为）：
//   - int / int8 / int16 / int32 / int64 / uint8 / uint16 / uint32 / uint64 → bigint
//   - string  (无 type tag)                                                  → text
//   - string  (gorm:"type:varchar(N)")                                       → character varying
//   - bool                                                                   → boolean
//   - float32 / float64                                                      → numeric (GORM PG 实测)
//   - time.Time / *time.Time / gorm.DeletedAt                                → timestamp with time zone
//   - []byte  / []uint8                                                      → bytea
//
// 不映射 integer（PG 4 字节）— 主站 4 表内不出现该类型；写了 gorm:"type:int" 也是 bigint。
func SpecFromGormModel(model interface{}) TableSpec {
	rt := reflect.TypeOf(model)
	if rt.Kind() == reflect.Ptr {
		rt = rt.Elem()
	}

	tableName := callTableName(model)
	if tableName == "" {
		tableName = ns.TableName(rt.Name())
	}

	spec := TableSpec{TableName: tableName}
	uniqueGroups := map[string][]string{} // index name → cols

	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := parseGormTag(f.Tag.Get("gorm"))

		// 跳过明确忽略的字段（gorm:"-" 或 gorm:"->"）
		if tag.ignore || tag.readOnly {
			continue
		}

		colName := tag.column
		if colName == "" {
			colName = ns.ColumnName(tableName, f.Name)
		}

		sqlType := mapGoTypeToPG(f.Type, tag)
		spec.Columns = append(spec.Columns, ColumnSpec{Name: colName, SQLType: sqlType})

		if tag.primaryKey {
			spec.PKFields = append(spec.PKFields, colName)
		}
		for _, idx := range tag.uniqueIndexes {
			uniqueGroups[idx] = append(uniqueGroups[idx], colName)
		}
	}

	// 按 index 名字典序输出 unique 组，保证 reflect 结果稳定可比对
	names := make([]string, 0, len(uniqueGroups))
	for n := range uniqueGroups {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		spec.Uniques = append(spec.Uniques, uniqueGroups[n])
	}
	return spec
}

type gormTag struct {
	column        string
	primaryKey    bool
	uniqueIndexes []string // unique index 组名
	customType    string   // gorm:"type:varchar(255)" 中的 varchar(255)
	ignore        bool     // gorm:"-"
	readOnly      bool     // gorm:"->"
}

// parseGormTag 解析 gorm:"k1;k2:v2;..." 标签。本函数仅识别本 story 关心的子集。
func parseGormTag(raw string) gormTag {
	var t gormTag
	if raw == "" {
		return t
	}
	for _, part := range strings.Split(raw, ";") {
		p := strings.TrimSpace(part)
		switch {
		case p == "-", p == "-:all", p == "-:migration":
			t.ignore = true
		case p == "->":
			t.readOnly = true
		case p == "primaryKey", p == "primary_key":
			t.primaryKey = true
		case strings.HasPrefix(p, "column:"):
			t.column = strings.TrimPrefix(p, "column:")
		case strings.HasPrefix(p, "type:"):
			t.customType = strings.TrimPrefix(p, "type:")
		case p == "uniqueIndex":
			t.uniqueIndexes = append(t.uniqueIndexes, "")
		case strings.HasPrefix(p, "uniqueIndex:"):
			name := strings.TrimPrefix(p, "uniqueIndex:")
			// uniqueIndex:foo,priority:1 — 取第一段作组名
			if comma := strings.Index(name, ","); comma >= 0 {
				name = name[:comma]
			}
			t.uniqueIndexes = append(t.uniqueIndexes, name)
		}
	}
	return t
}

// mapGoTypeToPG 把 reflect.Type 按 GORM PG dialect 默认行为映射为归一化 PG data_type。
func mapGoTypeToPG(rt reflect.Type, tag gormTag) string {
	// 优先尊重 gorm:"type:..." 显式覆盖
	if tag.customType != "" {
		return normalizePGType(tag.customType)
	}

	// 解引用指针
	if rt.Kind() == reflect.Ptr {
		rt = rt.Elem()
	}

	// time.Time / *time.Time / gorm.DeletedAt 单独处理（PG GORM 默认 timestamptz）
	if rt == reflect.TypeOf(time.Time{}) {
		return "timestamp with time zone"
	}
	if rt.PkgPath() == "gorm.io/gorm" && rt.Name() == "DeletedAt" {
		return "timestamp with time zone"
	}

	switch rt.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "bigint"
	case reflect.Bool:
		return "boolean"
	case reflect.Float32, reflect.Float64:
		// GORM PG dialect 把 float64 / float32 默认建为 numeric（实测 channels.balance）
		return "numeric"
	case reflect.String:
		return "text"
	case reflect.Slice:
		if rt.Elem().Kind() == reflect.Uint8 {
			return "bytea"
		}
		return "text" // JSON 字段一律 TEXT (CLAUDE.md Rule 2)
	case reflect.Struct:
		// 兜底：未识别的 struct 当 text 处理
		return "text"
	}
	return "text"
}

// normalizePGType 把 gorm tag 里写的类型片段归一化成 information_schema.data_type 风格。
//
// 注意：GORM PG dialect 把 Go int + `gorm:"type:int"` 也建成 bigint（PG 实测）。
// 这里把 `type:int` / `type:int4` / `type:integer` 统一归一为 bigint，避免误报漂移。
// 真正想要 PG `integer`（4字节）的代码必须显式写 `gorm:"type:int4"` —— 主站 4 表无此用法。
func normalizePGType(custom string) string {
	c := strings.ToLower(strings.TrimSpace(custom))
	switch {
	case strings.HasPrefix(c, "varchar"):
		return "character varying"
	case strings.HasPrefix(c, "char("):
		return "character"
	case c == "text":
		return "text"
	case c == "bigint", c == "int8", c == "integer", c == "int", c == "int4":
		return "bigint"
	case c == "smallint", c == "int2":
		return "smallint"
	case c == "boolean", c == "bool":
		return "boolean"
	case c == "double precision", c == "float8", c == "float", c == "float64":
		// GORM PG dialect 默认 float64 → numeric；详见 mapGoTypeToPG
		return "numeric"
	case c == "real", c == "float4":
		return "real"
	case c == "numeric", strings.HasPrefix(c, "numeric"), strings.HasPrefix(c, "decimal"):
		return "numeric"
	case c == "bytea":
		return "bytea"
	case strings.HasPrefix(c, "timestamptz"), strings.HasPrefix(c, "timestamp with time zone"):
		return "timestamp with time zone"
	case strings.HasPrefix(c, "timestamp"):
		return "timestamp without time zone"
	}
	return c
}

// callTableName 反射调 model.TableName() 拿表名；不存在则返回空。
func callTableName(model interface{}) string {
	rv := reflect.ValueOf(model)
	m := rv.MethodByName("TableName")
	if !m.IsValid() {
		return ""
	}
	out := m.Call(nil)
	if len(out) != 1 || out[0].Kind() != reflect.String {
		return ""
	}
	return out[0].String()
}
