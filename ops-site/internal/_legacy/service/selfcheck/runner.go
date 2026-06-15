package selfcheck

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/alert/fallbackmail"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
)

// Runner 编排 4 个自检 + 三态分级 + 降级路径。
// 依赖都用 interface，便于单测 mock。
type Runner struct {
	db           *gorm.DB
	sqlClient    sqlExecClient   // selfcheck_select_1
	adminClient  adminPingClient // Ping
	fallbackMail *fallbackmail.Sender
	channels     []alert.Channel // 已实例化的告警渠道
	dataDir      string          // 归档根目录
}

// NewRunner 构造 Runner；channels 可为 nil（跳过渠道检查）。
func NewRunner(
	db *gorm.DB,
	sqlClient sqlExecClient,
	adminClient adminPingClient,
	fallbackMail *fallbackmail.Sender,
	channels []alert.Channel,
	dataDir string,
) *Runner {
	return &Runner{
		db:           db,
		sqlClient:    sqlClient,
		adminClient:  adminClient,
		fallbackMail: fallbackMail,
		channels:     channels,
		dataDir:      dataDir,
	}
}

// Run 执行完整月度自检，返回最终 severity 和汇总错误。
// now 通常传入 time.Now()，测试时可注入固定时间。
func (r *Runner) Run(ctx context.Context, now time.Time) (Severity, error) {
	failures := r.collectFailures(ctx, now)
	sev := classifySeverity(failures)

	switch sev {
	case SevHealthy:
		log.Printf("[selfcheck] all checks passed")
		return SevHealthy, nil
	case SevDegraded:
		if err := r.logDegraded(ctx, now, failures); err != nil {
			log.Printf("[selfcheck] logDegraded error: %v", err)
		}
		return SevDegraded, fmt.Errorf("selfcheck degraded: %d failures", len(failures))
	case SevCritical:
		if err := r.sendCriticalAlert(ctx, now, failures); err != nil {
			log.Printf("[selfcheck] sendCriticalAlert error: %v", err)
		}
		return SevCritical, fmt.Errorf("selfcheck critical: %d failures", len(failures))
	}

	return sev, nil
}

// collectFailures 依次运行 4 个检查，返回所有失败项。
func (r *Runner) collectFailures(ctx context.Context, now time.Time) []CheckFailure {
	var failures []CheckFailure

	if err := CheckMainstationPG(ctx, r.sqlClient); err != nil {
		failures = append(failures, CheckFailure{
			Name:     "mainstation_pg",
			Critical: true,
			Err:      err,
		})
	}

	if err := checkMainstationAdminAPI(ctx, r.adminClient); err != nil {
		failures = append(failures, CheckFailure{
			Name:     "mainstation_admin_api",
			Critical: true,
			Err:      err,
		})
	}

	if len(r.channels) > 0 {
		chResults := CheckAlertChannels(ctx, r.channels)
		failures = append(failures, aggregateChannelErrors(chResults)...)
	}

	if err := CheckPriorMonthArchive(ctx, r.dataDir, now); err != nil {
		failures = append(failures, CheckFailure{
			Name:     "prior_month_archive",
			Critical: true,
			Err:      err,
		})
	}

	return failures
}

// classifySeverity 三态分级。
//   - 无失败 → Healthy
//   - 任意 Critical=true → Critical
//   - 其余 → Degraded
func classifySeverity(failures []CheckFailure) Severity {
	if len(failures) == 0 {
		return SevHealthy
	}
	for _, f := range failures {
		if f.Critical {
			return SevCritical
		}
	}
	return SevDegraded
}

// sendCriticalAlert 优先走 fallback mail；不可用时降级到 generic dispatcher。
func (r *Runner) sendCriticalAlert(ctx context.Context, now time.Time, failures []CheckFailure) error {
	subject := fmt.Sprintf("[selfcheck] 月度自检失败 %s", now.Format("200601"))
	body := buildFailureBody(failures, now)

	// 同步写 audit_log（critical 级别）
	if err := opsdb.InsertAuditLog(ctx, r.db, &opsdb.AuditLog{
		Ts:         now,
		Actor:      "ops-site:auto:selfcheck",
		ObjectType: "cron",
		ObjectId:   "selfcheck",
		Action:     "critical",
		AfterJson:  body,
	}); err != nil {
		log.Printf("[selfcheck] critical audit_log insert failed: %v", err)
	}

	// 优先 fallback mail
	if r.fallbackMail != nil && r.fallbackMail.Configured() {
		if mailErr := r.fallbackMail.Send(ctx, subject, body); mailErr != nil {
			log.Printf("[selfcheck] fallback mail send failed: %v, falling back to generic dispatcher", mailErr)
			if dispErr := alert.Send(ctx, alert.Event{
				Channels: alert.DefaultChannels(),
				Title:    subject,
				Body:     body,
				DedupKey: "selfcheck-fallback-failed-" + now.Format("200601"),
				Severity: alert.SeverityError,
			}); dispErr != nil {
				log.Printf("[selfcheck] critical dispatcher fallback also failed: %v", dispErr)
				return fmt.Errorf("critical alert all paths failed: fallback mail err=%v, dispatcher err=%w", mailErr, dispErr)
			}
		}
		return nil
	}

	// fallback mail 未配置，降级到 generic dispatcher
	log.Printf("[selfcheck] fallback mail not configured, using generic dispatcher")
	return alert.Send(ctx, alert.Event{
		Channels: alert.DefaultChannels(),
		Title:    subject,
		Body:     body,
		DedupKey: "selfcheck-fallback-misconfigured-" + now.Format("200601"),
		Severity: alert.SeverityError,
	})
}

// logDegraded 仅写 audit_log，不发告警。
func (r *Runner) logDegraded(ctx context.Context, now time.Time, failures []CheckFailure) error {
	body := buildFailureBody(failures, now)
	return opsdb.InsertAuditLog(ctx, r.db, &opsdb.AuditLog{
		Ts:         now,
		Actor:      "ops-site:auto:selfcheck",
		ObjectType: "cron",
		ObjectId:   "selfcheck",
		Action:     "degraded",
		AfterJson:  body,
	})
}

// buildFailureBody 将失败列表格式化为可读文本，供告警 body 和 audit_log 使用。
func buildFailureBody(failures []CheckFailure, now time.Time) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("月度自检报告 %s\n\n", now.Format("2006-01")))
	sb.WriteString(fmt.Sprintf("失败项数: %d\n\n", len(failures)))
	for i, f := range failures {
		critLabel := "degraded"
		if f.Critical {
			critLabel = "critical"
		}
		sb.WriteString(fmt.Sprintf("%d. [%s] %s: %v\n", i+1, critLabel, f.Name, f.Err))
	}
	return sb.String()
}

// aggregateChannelErrors 将渠道检查结果转换为 CheckFailure 列表。
// 单个渠道失败不标 Critical（不阻断 cron），全部失败才标 Critical。
func aggregateChannelErrors(results []ChannelResult) []CheckFailure {
	if len(results) == 0 {
		return nil
	}

	var failed []ChannelResult
	for _, r := range results {
		if !r.OK {
			failed = append(failed, r)
		}
	}
	if len(failed) == 0 {
		return nil
	}

	// 全部渠道失败 → Critical
	allFailed := len(failed) == len(results)

	var out []CheckFailure
	for _, f := range failed {
		out = append(out, CheckFailure{
			Name:     CheckName("alert_channel:" + f.Channel),
			Critical: allFailed,
			Err:      f.Err,
		})
	}
	return out
}
