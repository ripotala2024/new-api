package modeltest

import (
	_ "embed"

	"github.com/goccy/go-yaml"
)

//go:embed prompts.yaml
var promptsYAML []byte

// PromptTpl 单条内置提示词模板（不含任何 SK/url 字段）。
type PromptTpl struct {
	Title  string `yaml:"title" json:"title"`
	Desc   string `yaml:"desc" json:"desc"`
	Prompt string `yaml:"prompt" json:"prompt"`
	Answer string `yaml:"answer,omitempty" json:"answer,omitempty"`
}

// PromptCategory 内置模板分类（有序）。
type PromptCategory struct {
	Name      string      `yaml:"name" json:"name"`
	Templates []PromptTpl `yaml:"templates" json:"templates"`
}

type promptLibrary struct {
	Categories []PromptCategory `yaml:"categories"`
}

// loadPrompts 解析内嵌模板库，返回有序分类列表。
func loadPrompts() ([]PromptCategory, error) {
	var lib promptLibrary
	if err := yaml.Unmarshal(promptsYAML, &lib); err != nil {
		return nil, err
	}
	return lib.Categories, nil
}
