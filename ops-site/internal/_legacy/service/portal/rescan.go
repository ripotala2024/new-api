package portal

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
)

// RescanResult 扫描结果（供启动期日志 / cron 复用）。
type RescanResult struct {
	Scanned  int
	Disabled int
	Errors   []error
}

// RescanAndDisableInvalid 扫描所有 enabled=true 的 portal_link，
// 用 urlvalidator.Validate 校验 URL；不通过的：
//   - 设 enabled=false（幂等：已禁的不再处理）
//   - 写 audit_log，actor 固定为 audit.AutoActor("portal_link_rescan")
//
// 设计意图：C11 SSRF 加固生效后，存量数据可能含 127.0.0.1 / 192.168 / 元数据 IP，
// 启动期一次性兜底防止旧链接继续暴露。
func RescanAndDisableInvalid(ctx context.Context, db *gorm.DB, mode urlvalidator.Mode) RescanResult {
	res := RescanResult{}
	links, err := opsdb.FindEnabledPortalLinks(ctx, db)
	if err != nil {
		res.Errors = append(res.Errors, fmt.Errorf("list enabled portal_links: %w", err))
		return res
	}
	res.Scanned = len(links)
	for i := range links {
		pl := &links[i]
		validateCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		validateErr := urlvalidator.Validate(validateCtx, pl.URL, mode)
		cancel()
		if validateErr == nil {
			continue
		}
		// dev 模式下 DNS 失败也算非致命；仅 ErrPrivateIP / ErrBadScheme / ErrEmpty / ErrParseError 视为违规要禁用。
		if !shouldDisable(validateErr) {
			res.Errors = append(res.Errors, fmt.Errorf("portal_link id=%d: %v", pl.Id, validateErr))
			continue
		}
		if disableErr := disableAndAudit(ctx, db, pl, validateErr); disableErr != nil {
			res.Errors = append(res.Errors, fmt.Errorf("disable portal_link id=%d: %w", pl.Id, disableErr))
			continue
		}
		res.Disabled++
		log.Printf("[portal-rescan] disabled portal_link id=%d url=%q reason=%v", pl.Id, pl.URL, validateErr)
	}
	return res
}

func shouldDisable(err error) bool {
	switch {
	case errors.Is(err, urlvalidator.ErrPrivateIP),
		errors.Is(err, urlvalidator.ErrBadScheme),
		errors.Is(err, urlvalidator.ErrEmpty),
		errors.Is(err, urlvalidator.ErrEmptyHost),
		errors.Is(err, urlvalidator.ErrParseError):
		return true
	}
	return false
}

func disableAndAudit(ctx context.Context, db *gorm.DB, pl *opsdb.PortalLink, reason error) error {
	before := *pl
	if err := opsdb.SetPortalLinkEnabled(ctx, db, pl.Id, false); err != nil {
		return err
	}
	after := *pl
	after.Enabled = false
	_, err := audit.Write(ctx, audit.Entry{
		Actor:      audit.SystemActor(),
		Action:     "portal_link.auto_disable",
		ObjectType: "portal_link",
		ObjectID:   strconv.FormatInt(pl.Id, 10),
		Before:     &before,
		After:      &after,
		Context:    map[string]any{"reason": reason.Error()},
	})
	return err
}
