package sqlexecclient

import (
	"embed"
	"fmt"
	"io/fs"
)

//go:embed templates/*.json
var templatesFS embed.FS

// TemplateData 模板原始数据
type TemplateData struct {
	Name     string
	JSONData []byte
}

// LoadTemplates 加载所有嵌入的模板 JSON
func LoadTemplates() ([]TemplateData, error) {
	entries, err := fs.ReadDir(templatesFS, "templates")
	if err != nil {
		return nil, fmt.Errorf("read templates dir: %w", err)
	}

	var templates []TemplateData
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		data, err := fs.ReadFile(templatesFS, "templates/"+entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", entry.Name(), err)
		}

		templates = append(templates, TemplateData{
			Name:     entry.Name(),
			JSONData: data,
		})
	}

	return templates, nil
}
