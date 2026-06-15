package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
)

var bootstrapAlertSecretsCmd = &cobra.Command{
	Use:   "bootstrap-alert-secrets",
	Short: "Bootstrap alert channel secrets into secret_store",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("load config: %w", err)
		}
		db, err := opsdb.Open(cfg)
		if err != nil {
			return fmt.Errorf("opsdb open: %w", err)
		}
		if _, err := opsdb.Migrate(db, opsdb.MigrationsFS); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		mgr := secret.New(db, []byte(cfg.SecretKey))

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		pairs := map[string]string{
			"alert.dingtalk.webhook_url": os.Getenv("OPS_SITE_BOOTSTRAP_DINGTALK_WEBHOOK_URL"),
			"alert.dingtalk.secret":      os.Getenv("OPS_SITE_BOOTSTRAP_DINGTALK_SECRET"),
			"alert.smtp.host":            os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_HOST"),
			"alert.smtp.port":            os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_PORT"),
			"alert.smtp.user":            os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_USER"),
			"alert.smtp.pass":            os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_PASS"),
			"alert.smtp.from":            os.Getenv("OPS_SITE_BOOTSTRAP_SMTP_FROM"),
			"alert.smtp_fallback.host":   os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_HOST"),
			"alert.smtp_fallback.port":   os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_PORT"),
			"alert.smtp_fallback.user":   os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_USER"),
			"alert.smtp_fallback.pass":   os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_PASS"),
			"alert.smtp_fallback.from":   os.Getenv("OPS_SITE_BOOTSTRAP_FALLBACK_SMTP_FROM"),
			"alert.webhook.url":          os.Getenv("OPS_SITE_BOOTSTRAP_WEBHOOK_URL"),
			"alert.webhook.secret":       os.Getenv("OPS_SITE_BOOTSTRAP_WEBHOOK_SECRET"),
		}

		created, updated := 0, 0
		for name, val := range pairs {
			if val == "" {
				continue
			}
			existing, getErr := mgr.Get(ctx, name)
			if setErr := mgr.Set(ctx, name, val); setErr != nil {
				return fmt.Errorf("set %s: %w", name, setErr)
			}
			if getErr != nil || existing == "" {
				created++
			} else {
				updated++
			}
		}
		fmt.Printf("bootstrap-alert-secrets: created=%d, updated=%d\n", created, updated)
		return nil
	},
}
