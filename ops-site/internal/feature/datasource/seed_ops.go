package datasource

import (
	"database/sql"
	_ "embed"
	"log/slog"
	"os"

	"github.com/goccy/go-yaml"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/datasourcestore"
)

//go:embed ops_seed.yaml
var opsSeedYAML []byte

// SeedOps 在 ds_linked_sites 中 category=ops 的行为空时，用内置/外部 YAML 灌入初始运维站点。
// 该分类非空即跳过（含用户已建数据）。失败仅记日志，不阻塞启动。
// 外部覆盖：env OPS_OPS_SEED 指向的文件优先；读取失败则回退内嵌种子。
func SeedOps(dst *datasourcestore.Store, logger *slog.Logger) {
	if logger == nil {
		logger = slog.Default()
	}
	existing, err := dst.ListLinked("ops")
	if err != nil {
		logger.Error("datasource seed: check ops sites failed", "err", err)
		return
	}
	if len(existing) > 0 {
		return
	}

	raw := loadOpsSeedBytes(logger)
	var file linkedSeedFile
	if err := yaml.Unmarshal(raw, &file); err != nil {
		logger.Error("datasource seed: parse ops seed yaml failed", "err", err)
		return
	}
	if len(file.Sites) == 0 {
		return
	}

	err = dst.WithTx(func(tx *sql.Tx) error {
		for _, s := range file.Sites {
			region, ok := normalizeRegion(s.Region)
			if !ok {
				logger.Warn("datasource seed: ops site region not in whitelist, kept as-is",
					"name", s.Name, "region", s.Region)
			}
			site := datasourcestore.LinkedSite{
				Name: s.Name, URL: s.URL, Icon: s.Icon, Region: region, Sort: s.Sort, Category: "ops",
			}
			if _, err := dst.CreateLinkedTx(tx, site); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		logger.Error("datasource seed: insert ops sites failed", "err", err)
		return
	}
	logger.Info("datasource seed: ops seed done", "count", len(file.Sites))
}

// loadOpsSeedBytes 返回运维种子 YAML 原始字节：OPS_OPS_SEED 指向的外部文件优先，
// 读取失败（含路径不存在）时记 warn 并回退内嵌种子。
func loadOpsSeedBytes(logger *slog.Logger) []byte {
	path := os.Getenv("OPS_OPS_SEED")
	if path == "" {
		return opsSeedYAML
	}
	b, err := os.ReadFile(path)
	if err != nil {
		logger.Warn("datasource seed: read external OPS_OPS_SEED failed, fallback to embedded",
			"path", path, "err", err)
		return opsSeedYAML
	}
	return b
}
