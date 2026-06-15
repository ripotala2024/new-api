// Command ops-site 是运维外壳的入口（cobra root + serve/templates-ensure/version）。
package main

import (
	"fmt"
	"os"

	"github.com/joho/godotenv"
	"github.com/spf13/cobra"

	"github.com/QuantumNous/new-api/ops-site/internal/shell/config"
)

// version 由 ldflags 注入，默认 dev。
var version = "dev"

func main() {
	root := &cobra.Command{
		Use:   "ops-site",
		Short: "运维外壳：多主站只读看板 + 受控操作",
	}

	var envPath, stationsPath string
	root.PersistentFlags().StringVar(&envPath, "env", ".env", "环境变量文件路径")
	root.PersistentFlags().StringVar(&stationsPath, "stations", "stations.yaml", "主站注册表路径")

	loadCfg := func() (*config.Config, error) {
		_ = godotenv.Load(envPath) // .env 缺失不致命，可纯用进程环境变量
		return config.Load(stationsPath)
	}

	root.AddCommand(&cobra.Command{
		Use:   "serve",
		Short: "启动 HTTP 服务",
		RunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := loadCfg()
			if err != nil {
				return err
			}
			return runServe(cfg)
		},
	})

	root.AddCommand(&cobra.Command{
		Use:   "templates-ensure",
		Short: "校验主站 SQL 模板齐备（P1 接入）",
		RunE: func(_ *cobra.Command, _ []string) error {
			if _, err := loadCfg(); err != nil {
				return err
			}
			fmt.Println("templates-ensure: P0 骨架占位，无模板校验")
			return nil
		},
	})

	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "打印版本",
		Run: func(_ *cobra.Command, _ []string) {
			fmt.Printf("ops-site %s\n", version)
		},
	})

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
