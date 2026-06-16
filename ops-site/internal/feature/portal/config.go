package portal

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/goccy/go-yaml"
)

// SiteRow 是一个关联系统站点（id 为配置文件内稳定主键，供逐条 CRUD 定位）。
type SiteRow struct {
	ID   int64  `yaml:"id" json:"id"`
	Name string `yaml:"name" json:"name"`
	URL  string `yaml:"url" json:"url"`
	Icon string `yaml:"icon,omitempty" json:"icon"`
	Sort int    `yaml:"sort" json:"sort"`
}

type portalConfig struct {
	Sites []SiteRow `yaml:"sites" json:"sites"`
}

// saveMu 串行化配置文件写回，避免并发 CRUD 写坏 yaml。
var saveMu sync.Mutex

// loadPortalConfig 读 portal.yaml，文件缺失则返回空列表（降级，不报错）。
func loadPortalConfig(path string) ([]SiteRow, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []SiteRow{}, nil
		}
		return nil, err
	}
	var cfg portalConfig
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if cfg.Sites == nil {
		return []SiteRow{}, nil
	}
	return cfg.Sites, nil
}

// savePortalConfig 全量写回站点列表到 portal.yaml（先写临时文件再原子 rename）。
func savePortalConfig(path string, sites []SiteRow) error {
	saveMu.Lock()
	defer saveMu.Unlock()
	if sites == nil {
		sites = []SiteRow{}
	}
	raw, err := yaml.Marshal(portalConfig{Sites: sites})
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".portal-*.yaml")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}
