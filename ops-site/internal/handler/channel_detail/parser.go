// ops-site/internal/handler/channel_detail/parser.go
package channeldetail

import (
	"strings"

	"github.com/QuantumNous/new-api/ops-site/internal/cron/probe"
)

// parseSystemMetadata 从 sqlexecclient 查询结果解析系统侧元数据
// 输入：map[string]interface{} from sqlexecclient QueryResult
func parseSystemMetadata(row map[string]interface{}) *SystemMetadata {
	meta := &SystemMetadata{
		ID:       int(row["id"].(float64)),
		Name:     row["name"].(string),
		Type:     int(row["type"].(float64)),
		BaseURL:  row["base_url"].(string),
		Group:    row["group"].(string),
		Priority: int(row["priority"].(float64)),
		Weight:   int(row["weight"].(float64)),
	}

	// 解析 models 字段（逗号分隔字符串 → []string）
	if modelsStr, ok := row["models"].(string); ok && modelsStr != "" {
		meta.Models = strings.Split(modelsStr, ",")
	}

	return meta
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
