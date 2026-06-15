// ops-site/internal/handler/channel_detail/parser.go
package channeldetail

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/cron/probe"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// channelRow 与 channels_get_by_id 模板的 SELECT 列严格对齐（用于 ScanRows）。
type channelRow struct {
	ID       int64  `gorm:"column:id"`
	Name     string `gorm:"column:name"`
	Type     int64  `gorm:"column:type"`
	BaseURL  string `gorm:"column:base_url"`
	Group    string `gorm:"column:group"`
	Models   string `gorm:"column:models"`
	Priority int64  `gorm:"column:priority"`
	Weight   int64  `gorm:"column:weight"`
}

// parseSystemMetadata 从 sqlexecclient QueryResult 安全解析系统侧元数据。
// 使用 ScanRows 避免裸类型断言 panic（C2 修复）。
func parseSystemMetadata(result *sqlexecclient.QueryResult) (*SystemMetadata, error) {
	if result == nil {
		return nil, fmt.Errorf("result is nil")
	}
	var rows []channelRow
	if _, err := sqlexecclient.ScanRows(result, &rows); err != nil {
		return nil, fmt.Errorf("scan channel row: %w", err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("no rows returned")
	}

	r := rows[0]
	meta := &SystemMetadata{
		ID:       int(r.ID),
		Name:     r.Name,
		Type:     int(r.Type),
		BaseURL:  r.BaseURL,
		Group:    r.Group,
		Priority: int(r.Priority),
		Weight:   int(r.Weight),
	}

	// 解析 models 字段（逗号分隔字符串 → []string）
	if r.Models != "" {
		meta.Models = strings.Split(r.Models, ",")
	}

	return meta, nil
}

// parseUpstreamMetadata 从 probe_history.metadata_json 解析上游侧元数据
// 当前 probe.Metadata 结构仅包含 models 列表（OpenAI /v1/models 格式）
// Region / RateLimit 字段暂不支持（返回 nil）
func parseUpstreamMetadata(metadataJSON string) *UpstreamMetadata {
	probeMeta, err := probe.ParseMetadata(metadataJSON)
	if err != nil || probeMeta == nil {
		return nil
	}

	// 提取 model ID 列表
	var models []string
	for _, m := range probeMeta.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}

	if len(models) == 0 {
		return nil
	}

	return &UpstreamMetadata{
		Models:    models,
		Region:    "",  // probe.Metadata 当前不包含 region 信息
		RateLimit: nil, // probe.Metadata 当前不包含 rate limit 信息
	}
}
