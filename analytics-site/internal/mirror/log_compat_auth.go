package mirror

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
)

const traceGrantParent = "https://trace-lookup.invalid"

var errTraceCacheUnavailable = errors.New("trace authorization cache unavailable")

type logCompatGrantCheck func(context.Context, int64, string) (bool, error)
type logCompatGrantConsume func(context.Context, string) (bool, error)

// Parse all credential forms accepted by the source dashboard middleware.
// A raw PAT must not fall through to the old profile:read identity check.
func logCompatAuthorization(r *http.Request) string {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) == 1 {
		return parts[0]
	}
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return parts[1]
	}
	return ""
}

func authorizeLogCompat(w http.ResponseWriter, r *http.Request, legacy func() bool, check logCompatGrantCheck, consume logCompatGrantConsume) bool {
	w.Header().Set("Cache-Control", "no-store")
	token := logCompatAuthorization(r)
	if strings.HasPrefix(token, "nap_") {
		selfFail(w, http.StatusForbidden, "trace authorization receipt required")
		return false
	}
	if !strings.HasPrefix(token, "aeg_") {
		// Preserve the original legacy/session identity contract. The source
		// still determines retirement, revocation and the current owner role.
		return legacy()
	}
	raw, uid, valid := validEmbedCredential(r.Header.Get("Authorization"), r.Header.Get("New-Api-User"))
	if !valid || !validEmbedSourceGrant(raw) {
		selfFail(w, http.StatusForbidden, "invalid trace authorization receipt")
		return false
	}
	allowed, err := check(r.Context(), uid, raw)
	if err != nil {
		selfFail(w, http.StatusServiceUnavailable, "trace authorization unavailable")
		return false
	}
	if !allowed {
		selfFail(w, http.StatusForbidden, "trace authorization denied")
		return false
	}
	used, err := consume(r.Context(), raw)
	if err != nil {
		selfFail(w, http.StatusServiceUnavailable, "trace authorization unavailable")
		return false
	}
	if !used {
		selfFail(w, http.StatusUnauthorized, "trace authorization already used")
		return false
	}
	return true
}

func (s *Server) authenticateLogCompat(w http.ResponseWriter, r *http.Request, a *selfRankingService) bool {
	if s.activationBlocked() {
		selfFail(w, http.StatusServiceUnavailable, "trace source unavailable")
		return false
	}
	return authorizeLogCompat(w, r, func() bool {
		_, ok := a.authenticateMinRole(w, r, 10)
		return ok
	}, func(ctx context.Context, uid int64, raw string) (bool, error) {
		// Fixed-source PG verifies the receipt's purpose, token fingerprint,
		// scope hash, role, live auth version, expiry and owner status.
		return s.opt.Source.embedSourceGrant(ctx, uid, raw, "trace-lookup", traceGrantParent, false)
	}, func(ctx context.Context, raw string) (bool, error) {
		if s.cache == nil || s.cache.client == nil {
			return false, errTraceCacheUnavailable
		}
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		// Same replay namespace as iframe grants. Never use an independent
		// marker that could redeem the same receipt a second time.
		return s.cache.client.SetNX(ctx, s.cache.prefix+"embed-source-grant-v1:"+embedSourceGrantHash(raw), "1", 3*time.Minute).Result()
	})
}
