package portal

import (
	"os"

	"github.com/goccy/go-yaml"
)

// Site 单个号池/导航站点（无 SK）。
type Site struct {
	Name string `yaml:"name" json:"name"`
	URL  string `yaml:"url" json:"url"`
}

type portalConfig struct {
	Sites []Site `yaml:"sites" json:"sites"`
}

// loadPortalConfig 读 portal.yaml，文件缺失则返回空列表（降级，不报错）。
func loadPortalConfig(path string) ([]Site, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []Site{}, nil
		}
		return nil, err
	}
	var cfg portalConfig
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if cfg.Sites == nil {
		return []Site{}, nil
	}
	return cfg.Sites, nil
}
