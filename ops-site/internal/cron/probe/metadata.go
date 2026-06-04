// ops-site/internal/cron/probe/metadata.go
package probe

import "github.com/QuantumNous/new-api/common"

// Metadata 探活元数据结构（OpenAI /v1/models 响应格式）
type Metadata struct {
	Data   []Model `json:"data,omitempty"`
	Object string  `json:"object,omitempty"` // "list"
}

// Model 单个模型信息
type Model struct {
	ID         string      `json:"id"`
	Object     string      `json:"object,omitempty"`      // "model"
	Created    int64       `json:"created,omitempty"`     // Unix timestamp
	OwnedBy    string      `json:"owned_by,omitempty"`    // "openai", "organization-owner"
	Permission []Permission `json:"permission,omitempty"` // 部分上游可能返回
	Root       string      `json:"root,omitempty"`        // 部分上游可能返回
	Parent     string      `json:"parent,omitempty"`      // 部分上游可能返回
}

// Permission 模型权限信息（部分上游返回）
type Permission struct {
	ID                 string `json:"id,omitempty"`
	Object             string `json:"object,omitempty"`
	Created            int64  `json:"created,omitempty"`
	AllowCreateEngine  bool   `json:"allow_create_engine,omitempty"`
	AllowSampling      bool   `json:"allow_sampling,omitempty"`
	AllowLogprobs      bool   `json:"allow_logprobs,omitempty"`
	AllowSearchIndices bool   `json:"allow_search_indices,omitempty"`
	AllowView          bool   `json:"allow_view,omitempty"`
	AllowFineTuning    bool   `json:"allow_fine_tuning,omitempty"`
	Organization       string `json:"organization,omitempty"`
	Group              string `json:"group,omitempty"`
	IsBlocking         bool   `json:"is_blocking,omitempty"`
}

// ParseMetadata 解析 probe_history.metadata_json 为结构化数据
// 容错：空字符串返回 nil；字段缺失保持 zero value
func ParseMetadata(jsonStr string) (*Metadata, error) {
	if jsonStr == "" {
		return nil, nil
	}

	var meta Metadata
	if err := common.Unmarshal([]byte(jsonStr), &meta); err != nil {
		return nil, err
	}

	return &meta, nil
}
