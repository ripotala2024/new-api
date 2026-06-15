package schemaassert

import (
	"github.com/QuantumNous/new-api/pkg/sqltpl"
)

// TemplateInformationSchemaColumns 是拉取 PG information_schema.columns 的模板。
// 命名 = "schemaassert.information_schema.columns"，DbOp=query，单参数 = 表名。
//
// 注意：本 story 仅起草放在 ops-site 侧；不调主站 controller.CreateSqlTemplate 注册。
// Story 0.3 接入 sqlexecclient 时把本模板搬到主站 SqlTemplate 表。
var TemplateInformationSchemaColumns = sqltpl.Template{
	Name:    "schemaassert.information_schema.columns",
	DbOp:    sqltpl.DbOpQuery,
	SQLText: `SELECT column_name, data_type, is_nullable, character_maximum_length FROM information_schema.columns WHERE table_name = ? ORDER BY ordinal_position`,
	Params: []sqltpl.ParamSpec{
		{Name: "table_name", Type: "string", Required: true},
	},
}

// TemplateTableConstraints 拉 PG primary_key / unique 约束。
var TemplateTableConstraints = sqltpl.Template{
	Name: "schemaassert.information_schema.constraints",
	DbOp: sqltpl.DbOpQuery,
	SQLText: `SELECT
		tc.constraint_type,
		kcu.column_name
	FROM information_schema.table_constraints tc
	JOIN information_schema.key_column_usage kcu
	  ON tc.constraint_name = kcu.constraint_name AND tc.table_name = kcu.table_name
	WHERE tc.table_name = ?
	  AND tc.constraint_type IN ('PRIMARY KEY', 'UNIQUE')
	ORDER BY tc.constraint_name, kcu.ordinal_position`,
	Params: []sqltpl.ParamSpec{
		{Name: "table_name", Type: "string", Required: true},
	},
}
