package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

// bootstrapSecretStoreCmd 把 .env 中的 OPS_SITE_ADMIN_TOKEN_BOOTSTRAP / OPS_SITE_ADMIN_USER_ID
// 一次性加密落入 secret_store 表，落库后 chb 应从 .env 删除明文值。
//
//	./ops-site bootstrap-secret-store
//
// 退出码：0 = 成功；非 0 = 主密钥校验失败 / 必填缺失 / DB 写失败
var bootstrapSecretStoreCmd = &cobra.Command{
	Use:   "bootstrap-secret-store",
	Short: "Encrypt admin token + user id into secret_store (run once at provisioning)",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}

		if err := secret.ValidateMasterKey(cfg.Mode, cfg.SecretKey); err != nil {
			return fmt.Errorf("validate master key: %w", err)
		}
		if strings.TrimSpace(cfg.AdminTokenBootstrap) == "" {
			return fmt.Errorf("OPS_SITE_ADMIN_TOKEN_BOOTSTRAP is required for bootstrap")
		}
		if strings.TrimSpace(cfg.AdminUserIdBootstrap) == "" {
			return fmt.Errorf("OPS_SITE_ADMIN_USER_ID is required for bootstrap")
		}

		db, err := opsdb.Open(cfg)
		if err != nil {
			return fmt.Errorf("opsdb open: %w", err)
		}
		if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
			return fmt.Errorf("opsdb migrate: %w", err)
		}

		mgr := secret.New(db, []byte(cfg.SecretKey))
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := mgr.Set(ctx, "mainstation_admin_token", cfg.AdminTokenBootstrap); err != nil {
			return fmt.Errorf("set admin token: %w", err)
		}
		if err := mgr.Set(ctx, "mainstation_admin_user_id", cfg.AdminUserIdBootstrap); err != nil {
			return fmt.Errorf("set admin user id: %w", err)
		}

		fmt.Println("bootstrap-secret-store: ok (admin_token + admin_user_id encrypted)")
		fmt.Println("NEXT: remove OPS_SITE_ADMIN_TOKEN_BOOTSTRAP and OPS_SITE_ADMIN_USER_ID from .env")
		return nil
	},
}

func init() {
	rootCmd.AddCommand(bootstrapSecretStoreCmd)
}
