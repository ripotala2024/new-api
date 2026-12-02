package datasource

// Independent, operator-only candidate entry point. Never called by PollJob.
// The legacy queries are reused verbatim; they do not expose source receipts
// sufficient for financial acceptance. Nothing here writes history or alerts.

import (
	"context"
	"errors"
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type SkillQueryConfig struct {
	TargetID       string   `json:"target_id"`
	AccountRef     string   `json:"account_ref"`
	SiteType       string   `json:"site_type"`
	BaseURL        string   `json:"base_url"`
	AllowedOrigins []string `json:"allowed_origins"`
	Currency       string   `json:"expected_currency"`
	UserID         int64    `json:"user_id"`
	Adapter        string   `json:"adapter"`
	CDPURL         string   `json:"cdp_url"`
	LoginPattern   string   `json:"login_url_pattern"`
}

type SkillEvidence struct {
	Kind            string   `json:"kind"`
	ArtifactRef     *string  `json:"artifact_ref"`
	Field           string   `json:"field"`
	Amount          *float64 `json:"amount"`
	Currency        *string  `json:"currency"`
	RawExcerpt      *string  `json:"raw_excerpt"`
	AccountVerified bool     `json:"account_verified"`
}

type SkillQueryResult struct {
	Version             string          `json:"version"`
	Status              string          `json:"status"`
	TargetID            string          `json:"target_id"`
	AccountRef          string          `json:"account_ref"`
	SiteType            string          `json:"site_type"`
	AccountVerified     bool            `json:"account_verified"`
	Source              string          `json:"source"`
	Balance             *float64        `json:"balance"`
	Currency            *string         `json:"currency"`
	BalanceKind         string          `json:"balance_kind"`
	Today               *float64        `json:"today"`
	Week                *float64        `json:"week"`
	Month               *float64        `json:"month"`
	Total               *float64        `json:"total"`
	Windows             map[string]any  `json:"windows"`
	Evidence            []SkillEvidence `json:"evidence"`
	CollectedAt         string          `json:"collected_at"`
	ErrorCode           *string         `json:"error_code"`
	HumanActionRequired bool            `json:"human_action_required"`
	RecipeRef           *string         `json:"recipe_ref"`
}

var skillRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,119}$`)

func skillOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

func validateSkillQuery(c SkillQueryConfig, token string) error {
	bad := errors.New("invalid trusted collector configuration")
	if !skillRef.MatchString(c.TargetID) || !skillRef.MatchString(c.AccountRef) || len(c.AllowedOrigins) == 0 || len(c.AllowedOrigins) > 10 {
		return bad
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || skillOrigin(c.BaseURL) == "" || u.RawQuery != "" || u.ForceQuery {
		return bad
	}
	origin := skillOrigin(c.BaseURL)
	if c.SiteType == "kimi" {
		origin = "https://api.moonshot.cn"
	}
	allowed := false
	for _, a := range c.AllowedOrigins {
		if skillOrigin(a) != strings.ToLower(a) {
			return bad
		}
		if strings.ToLower(a) == origin {
			allowed = true
		}
	}
	if !allowed {
		return bad
	}
	switch c.SiteType {
	case "new-api":
		if c.UserID <= 0 || c.Currency != "USD" {
			return bad
		}
	case "sub2api", "tinsura":
		if c.Currency != "USD" {
			return bad
		}
	case "kimi":
		if c.Currency != "CNY" {
			return bad
		}
	case "teamo":
		if c.Currency != "USD" && c.Currency != "CNY" {
			return bad
		}
	case "kiro":
		if c.Currency != "CREDIT" {
			return bad
		}
	case "rpa":
		if _, ok := lookupRPAAdapter(c.Adapter); !ok || skillOrigin(c.CDPURL) == "" || (c.Currency != "USD" && c.Currency != "CNY") {
			return bad
		}
		if token != "" {
			return bad // legacy browser uses its own session, not a protocol token
		}
	default:
		return bad
	}
	if c.SiteType != "rpa" && (strings.TrimSpace(token) == "" || c.CDPURL != "" || c.Adapter != "" || u.Fragment != "") {
		return bad
	}
	return nil
}

func skillErrorCode(err error) (string, bool) {
	var captcha RPACaptchaError
	var auth RPAAuthExpiredError
	msg := strings.ToLower(err.Error())
	switch {
	case errors.As(err, &captcha):
		return "captcha", true
	case errors.As(err, &auth), strings.Contains(msg, "auth-expired"), strings.Contains(msg, "auth failed"), strings.Contains(msg, "status 401"), strings.Contains(msg, "status 403"), strings.Contains(msg, "key invalid"):
		return "auth_expired", true
	case errors.Is(err, context.DeadlineExceeded), strings.Contains(msg, "timeout"):
		return "timeout", false
	case strings.Contains(msg, "status 429"):
		return "rate_limited", false
	case strings.Contains(msg, "no balance"), strings.Contains(msg, "no balances"), strings.Contains(msg, "no-balance"):
		return "data_missing", false
	case strings.Contains(msg, "request:"), strings.Contains(msg, "dial "):
		return "network", false
	default:
		return "adapter_failed", false
	}
}

// SkillQueryCandidate is only for a trusted, isolated operator process.
// The caller MUST enforce egress/redirect restrictions and a dedicated CDP
// profile; the old HTTP client/CDP implementation is not a security sandbox.
// Do not expose this function, its config, token, or shell to an AI agent.
// The result is NEVER success: independent original-source evidence is required.
func SkillQueryCandidate(ctx context.Context, c SkillQueryConfig, token string) (SkillQueryResult, error) {
	if err := validateSkillQuery(c, token); err != nil {
		return SkillQueryResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	r := SkillQueryResult{
		Version: "1", Status: "candidate", TargetID: c.TargetID, AccountRef: c.AccountRef,
		SiteType: c.SiteType, Source: "legacy_protocol", BalanceKind: "unknown",
		Windows: map[string]any{}, Evidence: []SkillEvidence{},
	}
	var value float64
	var err error
	switch c.SiteType {
	case "new-api":
		value, err = QueryBalance(ctx, c.BaseURL, token, c.UserID)
	case "sub2api":
		value, err = QueryBalanceSub2API(ctx, c.BaseURL, token, c.UserID)
	case "kimi":
		value, err = QueryBalanceKimi(ctx, c.BaseURL, token, c.UserID)
	case "teamo":
		value, err = QueryBalanceTeamo(ctx, c.BaseURL, token, c.UserID)
	case "kiro":
		value, err = QueryBalanceKiro(ctx, c.BaseURL, token, c.UserID)
	case "tinsura":
		value, err = QueryBalanceTinsura(ctx, c.BaseURL, token, c.UserID)
	case "rpa":
		r.Source = "legacy_rpa"
		var snap RPASnapshot
		snap, err = queryRPABalance(ctx, c.CDPURL, c.BaseURL, c.Adapter, "", c.LoginPattern)
		value = snap.Balance
	}
	r.CollectedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err != nil {
		code, human := skillErrorCode(err)
		r.Status = "failed"
		if human {
			r.Status = "human_required"
		}
		r.ErrorCode, r.HumanActionRequired = &code, human
		return r, nil
	}
	if math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 1e9 {
		code := "unverified"
		r.Status, r.ErrorCode = "failed", &code
		return r, nil
	}
	// The legacy new-api, Kimi, Kiro and RPA parsers may turn a missing
	// field into zero. Suppress ambiguous zero entirely until raw evidence.
	switch c.SiteType {
	case "new-api", "kimi", "kiro", "rpa":
		if value != 0 {
			r.Balance = &value
		}
	default:
		r.Balance = &value
	}
	// Teamo ignores the response currency and RPA trusts external config.
	// For those types we do not claim a known currency.
	switch c.SiteType {
	case "new-api", "sub2api", "kimi", "tinsura", "kiro":
		cur := c.Currency
		r.Currency = &cur
	}
	if c.SiteType == "kiro" {
		r.BalanceKind = "credits"
	}
	// Do not copy legacy consumption: several adapters approximate windows.
	// A receipt contains no raw response, credential or account proof.
	r.Evidence = append(r.Evidence, SkillEvidence{
		Kind: "receipt", Field: "balance", Amount: r.Balance, Currency: r.Currency,
	})
	code := "unverified"
	r.ErrorCode = &code
	return r, nil
}
