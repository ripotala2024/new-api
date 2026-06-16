package modeltest

import (
	_ "embed"

	"github.com/goccy/go-yaml"
)

//go:embed prompts.yaml
var promptsYAML []byte

// PromptTpl 单条提示词模板（不含任何 SK/url 字段）。
type PromptTpl struct {
	Title  string `yaml:"title" json:"title"`
	Desc   string `yaml:"desc" json:"desc"`
	Prompt string `yaml:"prompt" json:"prompt"`
	Answer string `yaml:"answer,omitempty" json:"answer,omitempty"`
}

// loadPrompts 解析内嵌模板库，返回 分类 → 模板列表。
func loadPrompts() (map[string][]PromptTpl, error) {
	m := map[string][]PromptTpl{}
	if err := yaml.Unmarshal(promptsYAML, &m); err != nil {
		return nil, err
	}
	return m, nil
}
