package selfcheck

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/adminclient"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
	_ "github.com/glebarez/go-sqlite"
)

type sqlExecClient interface {
	Exec(ctx context.Context, name string, params map[string]interface{}) (*sqlexecclient.QueryResult, error)
}

type adminPingClient interface {
	Ping(ctx context.Context) error
}

func CheckMainstationPG(ctx context.Context, c sqlExecClient) error {
	_, err := c.Exec(ctx, "selfcheck_select_1", nil)
	return err
}

func CheckMainstationAdminAPI(ctx context.Context, c *adminclient.Client) error {
	return checkMainstationAdminAPI(ctx, c)
}

func checkMainstationAdminAPI(ctx context.Context, c adminPingClient) error {
	return c.Ping(ctx)
}

func CheckAlertChannels(ctx context.Context, channels []alert.Channel) []ChannelResult {
	results := make([]ChannelResult, 0, len(channels))
	for _, ch := range channels {
		name := ch.Name()
		err := ch.Send(ctx, alert.Event{
			Channels: []string{name},
			Title:    "[selfcheck] 月度自检测试消息",
			Body:     "ops-site 月度自检 — 收到此消息说明渠道 " + name + " 连通正常",
			DedupKey: "selfcheck-test-" + name,
			Severity: alert.SeverityInfo,
		})
		results = append(results, ChannelResult{Channel: name, OK: err == nil, Err: err})
	}
	return results
}

func CheckPriorMonthArchive(ctx context.Context, dataDir string, now time.Time) error {
	lastMonth := now.AddDate(0, -1, 0).Format("200601")
	archivePath := filepath.Join(dataDir, "archives", fmt.Sprintf("ops-site-archive-%s.db", lastMonth))
	info, err := os.Stat(archivePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("archive file not found: %s", archivePath)
		}
		return fmt.Errorf("stat archive: %w", err)
	}
	if info.Size() == 0 {
		return fmt.Errorf("archive file is empty: %s", archivePath)
	}

	db, err := sql.Open("sqlite", archivePath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer db.Close()

	var n int
	err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='probe_history'").Scan(&n)
	if err != nil {
		return fmt.Errorf("query archive schema: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("archive missing probe_history table: %s", archivePath)
	}
	return nil
}
