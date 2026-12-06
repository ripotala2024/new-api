package mirror

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func validEmbedSourceGrant(raw string) bool {
	if !strings.HasPrefix(raw, "aeg_") || len(raw) != 68 {
		return false
	}
	b, err := hex.DecodeString(raw[4:])
	return err == nil && len(b) == 32 && raw[4:] == hex.EncodeToString(b)
}

func embedSourceGrantHash(raw string) string {
	sum := sha256.Sum256([]byte("analytics-embed-grant-v1|" + raw))
	return hex.EncodeToString(sum[:])
}

// The fixed source DB is the binding: a receipt from a different New API
// database has no matching row here. We do not send the long-lived PAT to
// Analytics or introduce a shared signing secret. The row is compared with
// the current token and owner, including the original scope representation.
func (s Source) embedSourceGrant(ctx context.Context, uid int64, raw, page, parent string, billWrite bool) (bool, error) {
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, sourceTimeoutKey{}, 5), 5*time.Second)
	defer cancel()
	conn, err := s.connect(ctx)
	if err != nil {
		return false, errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")
	}
	defer conn.Close(context.Background())
	var ok bool
	err = conn.QueryRow(ctx, `SELECT EXISTS(
 SELECT 1 FROM public.analytics_embed_grants g
 JOIN public.user_access_tokens t ON t.id=g.token_id AND t.user_id=g.user_id
 JOIN public.users u ON u.id=g.user_id
 WHERE g.hash=$1 AND g.user_id=$2 AND g.page=$3 AND g.parent=$4 AND g.bill_write=$5
 AND g.expires_at>$6 AND (t.expires_at<=0 OR t.expires_at>$6)
 AND t.token_hash=g.token_ref AND encode(sha256(convert_to(t.scopes::text,'UTF8')),'hex')=g.scope_hash
 AND u.role=g.role AND u.role IN (10,100) AND u.auth_version=g.auth_version
 AND (g.page NOT IN ('error-governance','error-overview','error-alert-delivery') OR u.role=100)
 AND u.status=1 AND u.deleted_at IS NULL AND btrim(u.username)<>''
 )`, embedSourceGrantHash(raw), uid, page, parent, billWrite, time.Now().Unix()).Scan(&ok)
	if err != nil {
		return false, errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")
	}
	return ok, nil
}

// Old sources had neither the scoped-token table nor the receipt table.
// Once either migration is present, a missing/invalid retirement option is
// NOT treated as a legacy source. Only the still-active transition is valid.
func modernEmbedSource(ctx context.Context, conn *pgx.Conn) (bool, error) {
	var modern bool
	err := conn.QueryRow(ctx, `SELECT to_regclass('public.user_access_tokens') IS NOT NULL OR
 to_regclass('public.analytics_embed_grants') IS NOT NULL`).Scan(&modern)
	return modern, err
}

func legacyEmbedAllowed(ctx context.Context, conn *pgx.Conn) (bool, error) {
	modern, err := modernEmbedSource(ctx, conn)
	if err != nil {
		return false, err
	}
	if !modern {
		return true, nil
	}
	var value string
	if err := conn.QueryRow(ctx, `SELECT value::text FROM public.options WHERE "key"=$1`, "LegacyAccessTokenRetireAt").Scan(&value); err != nil {
		return false, err
	}
	deadline, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || deadline <= 0 {
		return false, errors.New("invalid legacy retirement option")
	}
	return time.Now().Unix() < deadline, nil
}

func (s Source) probeEmbedSource(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := s.connect(ctx)
	if err != nil {
		return errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")
	}
	modern, err := modernEmbedSource(ctx, conn)
	_ = conn.Close(context.Background())
	if err != nil {
		return errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")
	}
	ok, err := s.embedAdmin(ctx, -1, "")
	if err != nil || ok {
		return errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")
	}
	if modern {
		ok, err = s.embedSourceGrant(ctx, -1, "aeg_"+strings.Repeat("0", 64), "overview", "https://probe.invalid", false)
		if err != nil || ok {
			return errors.New("EMBED_SOURCE_AUTH_UNAVAILABLE")
		}
	}
	return nil
}
