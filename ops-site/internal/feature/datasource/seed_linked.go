package datasource

import (
	"database/sql"
	_ "embed"
	"log/slog"
	"os"

	"github.com/goccy/go-yaml"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

//go:embed linked_seed.yaml
var linkedSeedYAML []byte

// linkedSeedFile 是关联系统种子 YAML 的顶层结构。
type linkedSeedFile struct {
	Sites []struct {
		Name   string `yaml:"name"`
		URL    string `yaml:"url"`
		Region string `yaml:"region"`
		Icon   string `yaml:"icon"`
		Sort   int    `yaml:"sort"`
	} `yaml:"sites"`
}

// SeedLinked 在 ds_linked_sites 整表为空时，用内置/外部 YAML 灌入初始关联站点。
// 表非空即跳过（含迁移来的旧数据、用户已建数据）。失败仅记日志，不阻塞启动。
// 外部覆盖：env OPS_LINKED_SEED 指向的文件优先；读取失败则回退内嵌种子。
func SeedLinked(dst *datasourcestore.Store, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	existing, err := dst.ListLinked("linked")
	if err != nil {
		logger.Error("datasource seed: check ds_linked_sites failed", "err", err)
		return
	}
	if len(existing) > 0 {
		return
	}

	raw := loadLinkedSeedBytes(logger)
	var file linkedSeedFile
	if err := yaml.Unmarshal(raw, &file); err != nil {
		logger.Error("datasource seed: parse linked seed yaml failed", "err", err)
		return
	}
	if len(file.Sites) == 0 {
		return
	}

	err = dst.WithTx(func(tx *sql.Tx) error {
		for _, s := range file.Sites {
			region, ok := normalizeRegion(s.Region)
			if !ok {
				logger.Warn("datasource seed: linked site region not in whitelist, kept as-is",
					"name", s.Name, "region", s.Region)
			}
			site := datasourcestore.LinkedSite{
				Name: s.Name, URL: s.URL, Icon: s.Icon, Region: region, Sort: s.Sort, Category: "linked",
			}
			if _, err := dst.CreateLinkedTx(tx, site); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		logger.Error("datasource seed: insert linked sites failed", "err", err)
		return
	}
	logger.Info("datasource seed: linked seed done", "count", len(file.Sites))
}

// loadLinkedSeedBytes 返回种子 YAML 原始字节：OPS_LINKED_SEED 指向的外部文件优先，
// 读取失败（含路径不存在）时记 warn 并回退内嵌种子。
func loadLinkedSeedBytes(logger *slog.Logger) []byte {
	path := os.Getenv("OPS_LINKED_SEED")
	if path == "" {
		return linkedSeedYAML
	}
	b, err := os.ReadFile(path)
	if err != nil {
		logger.Warn("datasource seed: read external OPS_LINKED_SEED failed, fallback to embedded",
			"path", path, "err", err)
		return linkedSeedYAML
	}
	return b
}
