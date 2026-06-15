package schemaassert

import (
	"github.com/QuantumNous/new-api/model"
)

// 4 张被 ops-site 复用的主站表的 spec 反射变量。
// Why 单文件聚拢而非 internal/repo/mainstation/：repo 包惯例语义是"持有 DB 连接 + CRUD"，
// 但 mainstation 永远不持 DB（铁律 10：主站读取一律 HTTP 不直连），留空壳目录是反模式。
//
// Story 0.3 的主站 row → DTO 反序列化结构定义另放 internal/upstream/sqlexecclient/dto/。
var (
	ChannelSpec = SpecFromGormModel(model.Channel{})
	TokenSpec   = SpecFromGormModel(model.Token{})
	UserSpec    = SpecFromGormModel(model.User{})
	LogSpec     = SpecFromGormModel(model.Log{})
)

// MainstationSpecs 顺序固定供 main.go 直接使用。
var MainstationSpecs = []TableSpec{ChannelSpec, TokenSpec, UserSpec, LogSpec}
