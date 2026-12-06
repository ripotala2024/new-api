package dingtalk

import (
	"bytes"
	"context"
	"crypto/hmac"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const defaultAPIBaseURL = "https://api.dingtalk.com"
const defaultUserInfoBaseURL = "https://oapi.dingtalk.com"

var (
	ErrNotConfigured = errors.New("dingtalk miniapp auth is not configured")
	ErrUnmappedUser  = errors.New("dingtalk user is not mapped to an ops user")
)

// Config 配置钉钉小程序免登交换和本地 Bearer Session。
type Config struct {
	ClientID     string
	ClientSecret string
	APIBaseURL   string
	UserInfoBaseURL string
	SessionKey   []byte
	UserMap      map[string]string
	SessionTTL   time.Duration
	HTTPClient   *http.Client
}

// LoginResult 是小程序登录接口返回值。
type LoginResult struct {
	Token     string `json:"token"`
	ExpiresIn int64  `json:"expires_in"`
	Username  string `json:"username"`
	UserID    string  `json:"dingtalk_user_id"`
}

// Authenticator 负责钉钉授权码换取身份和本地 Bearer Session。
type Authenticator struct {
	managed *managedStore
	client       *http.Client
	clientID     string
	clientSecret string
	apiBaseURL   string
	userInfoBaseURL string
	appTokenMu sync.Mutex
	appToken string
	appTokenExpiresAt time.Time
	sessionKey   []byte
	userMap      map[string]string
	sessionTTL   time.Duration
	handoffMu    sync.Mutex
	handoffs     map[string]webHandoff
}

type webHandoff struct {
	token string
	username  string
	target    string
	expiresAt time.Time
}

const webHandoffTTL = 2 * time.Minute

// NewFromEnv 从环境变量构造认证器。
// 未配置任何钉钉凭据时返回 nil,nil，便于旧部署继续启动。
func NewFromEnv(client *http.Client, fallbackSessionKey []byte) (*Authenticator, error) {
	clientID := strings.TrimSpace(os.Getenv("OPS_DINGTALK_CLIENT_ID"))
	clientSecret := strings.TrimSpace(os.Getenv("OPS_DINGTALK_CLIENT_SECRET"))
	rawMap := strings.TrimSpace(os.Getenv("OPS_DINGTALK_USER_MAP"))
	if clientID == "" && clientSecret == "" && rawMap == "" {
		return nil, nil
	}
	if clientID == "" || clientSecret == "" {
		return nil, fmt.Errorf("%w: OPS_DINGTALK_CLIENT_ID and OPS_DINGTALK_CLIENT_SECRET are both required", ErrNotConfigured)
	}

	userMap, err := parseUserMap(rawMap)
	if err != nil {
		return nil, err
	}
	if len(userMap) == 0 {
		return nil, fmt.Errorf("%w: OPS_DINGTALK_USER_MAP is required", ErrNotConfigured)
	}

	sessionKey := []byte(strings.TrimSpace(os.Getenv("OPS_DINGTALK_SESSION_KEY")))
	if len(sessionKey) == 0 {
		sessionKey = append([]byte(nil), fallbackSessionKey...)
	}
	if len(sessionKey) < 32 {
		return nil, fmt.Errorf("%w: OPS_DINGTALK_SESSION_KEY or OPS_SESSION_KEY must be at least 32 bytes", ErrNotConfigured)
	}

	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return New(Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		APIBaseURL:   envOr("OPS_DINGTALK_API_BASE_URL", defaultAPIBaseURL),
		UserInfoBaseURL: envOr("OPS_DINGTALK_USERINFO_BASE_URL", defaultUserInfoBaseURL),
		SessionKey:   sessionKey,
		UserMap:      userMap,
		SessionTTL:   12 * time.Hour,
		HTTPClient:   client,
	})
}

// New 构造认证器，供测试和显式配置使用。
func New(cfg Config) (*Authenticator, error) {
	if cfg.ClientID == "" || cfg.ClientSecret == "" || len(cfg.SessionKey) < 32 || len(cfg.UserMap) == 0 {
		return nil, ErrNotConfigured
	}
	if cfg.APIBaseURL == "" {
		cfg.APIBaseURL = defaultAPIBaseURL
	}
	if cfg.UserInfoBaseURL == "" {
		cfg.UserInfoBaseURL = defaultUserInfoBaseURL
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 12 * time.Hour
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &Authenticator{
		client:       cfg.HTTPClient,
		clientID:     cfg.ClientID,
		clientSecret: cfg.ClientSecret,
		apiBaseURL:   strings.TrimRight(cfg.APIBaseURL, "/"),
		userInfoBaseURL: strings.TrimRight(cfg.UserInfoBaseURL, "/"),
		sessionKey:   append([]byte(nil), cfg.SessionKey...),
		userMap:      cfg.UserMap,
		sessionTTL:   cfg.SessionTTL,
		handoffs:     make(map[string]webHandoff),
	}, nil
}

// applicationAccessToken obtains and caches the enterprise application's token.
func (a *Authenticator) applicationAccessToken(ctx context.Context) (string, error) {
	a.appTokenMu.Lock()
	defer a.appTokenMu.Unlock()
	if a.appToken != "" && time.Now().Add(time.Minute).Before(a.appTokenExpiresAt) {
		return a.appToken, nil
	}
	var result struct {
		AccessToken string `json:"accessToken"`
		ExpireIn int64 `json:"expireIn"`
	}
	if err := a.requestJSON(ctx, http.MethodPost, a.apiBaseURL+"/v1.0/oauth2/accessToken", map[string]string{
		"appKey": a.clientID, "appSecret": a.clientSecret,
	}, "", &result); err != nil {
		return "", newLoginFailure("app_token", "app_token_failed", err)
	}
	if result.AccessToken == "" || result.ExpireIn <= 0 {
		return "", &LoginFailure{Stage: "app_token", Code: "app_token_invalid_response"}
	}
	a.appToken = result.AccessToken
	a.appTokenExpiresAt = time.Now().Add(time.Duration(result.ExpireIn) * time.Second)
	return a.appToken, nil
}

// Identity contains only attributes verified by DingTalk's corporate auth-code exchange.
type Identity struct {
	UserID string
	UnionID string
	Name string
}

func (a *Authenticator) exchangeIdentity(ctx context.Context, authCode string) (Identity, error) {
	authCode = strings.TrimSpace(authCode)
	if authCode == "" {
		return Identity{}, errors.New("auth_code is required")
	}
	token, err := a.applicationAccessToken(ctx)
	if err != nil {
		return Identity{}, err
	}
	var info struct {
		ErrCode *int `json:"errcode"`
		Result struct {
			UserID string `json:"userid"`
			UnionID string `json:"unionid"`
			Name string `json:"name"`
		} `json:"result"`
	}
	query := url.Values{"access_token": {token}}
	if err := a.requestJSON(ctx, http.MethodPost, a.userInfoBaseURL+"/topapi/v2/user/getuserinfo?"+query.Encode(),
		map[string]string{"code": authCode}, "", &info); err != nil {
		return Identity{}, newLoginFailure("user_identity", "identity_failed", err)
	}
	if info.ErrCode == nil || *info.ErrCode != 0 {
		if info.ErrCode != nil && (*info.ErrCode == 40014 || *info.ErrCode == 42001) {
			a.appTokenMu.Lock()
			if a.appToken == token {
				a.appToken = ""
			}
			a.appTokenMu.Unlock()
		}
		failure := &LoginFailure{Stage: "user_identity", Code: "identity_rejected"}
		if info.ErrCode != nil { failure.PlatformCode = *info.ErrCode }
		return Identity{}, failure
	}
	return Identity{UserID: strings.TrimSpace(info.Result.UserID), UnionID: strings.TrimSpace(info.Result.UnionID), Name: strings.TrimSpace(info.Result.Name)}, nil
}

// Login exchanges a corporate auth code; the managed deployment never authorizes an unapproved identity.
func (a *Authenticator) Login(ctx context.Context, authCode string) (LoginResult, error) {
	if a == nil {
		return LoginResult{}, ErrNotConfigured
	}
	if a.managed != nil {
		return a.managed.login(ctx, authCode)
	}
	identity, err := a.exchangeIdentity(ctx, authCode)
	if err != nil {
		return LoginResult{}, err
	}
	userID, unionID := identity.UserID, identity.UnionID
	username, unionUsername := a.userMap[userID], a.userMap[unionID]
	if username != "" && unionUsername != "" && username != unionUsername {
		return LoginResult{}, ErrUnmappedUser
	}
	if username == "" {
		userID, username = unionID, unionUsername
	}
	if userID == "" || username == "" {
		return LoginResult{}, ErrUnmappedUser
	}
	expiresAt := time.Now().Add(a.sessionTTL)
	return LoginResult{
		Token: a.sign(username, userID, expiresAt),
		ExpiresIn: int64(time.Until(expiresAt).Seconds()),
		Username: username,
		UserID: userID,
	}, nil
}

// VerifyRequest 校验 Authorization: Bearer <token>，返回已映射的 ops 用户名。
func (a *Authenticator) VerifyRequest(r *http.Request) (string, bool) {
	if a == nil || r == nil {
		return "", false
	}
	value := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(value, "Bearer ") {
		return "", false
	}
	return a.verify(strings.TrimSpace(strings.TrimPrefix(value, "Bearer ")))
}

// CreateWebHandoff creates a one-time short-lived code for opening the authenticated Web SPA in a miniapp web-view.
func (a *Authenticator) CreateWebHandoff(token string) (string, bool) {
	return a.CreateWebHandoffForTarget(token, "")
}

// CreateWebHandoffForTarget stores a server-validated SPA target with the single-use code.
func (a *Authenticator) CreateWebHandoffForTarget(token, target string) (string, bool) {
	if a == nil {
		return "", false
	}
	username, ok := a.verify(strings.TrimSpace(token))
	if !ok {
		return "", false
	}
	raw := make([]byte, 32)
	if _, err := cryptorand.Read(raw); err != nil {
		return "", false
	}
	code := base64.RawURLEncoding.EncodeToString(raw)
	now := time.Now()
	a.handoffMu.Lock()
	for key, handoff := range a.handoffs {
		if !now.Before(handoff.expiresAt) {
			delete(a.handoffs, key)
		}
	}
	a.handoffs[code] = webHandoff{token: token, username: username, target: target, expiresAt: now.Add(webHandoffTTL)}
	a.handoffMu.Unlock()
	return code, true
}

// ConsumeWebHandoff exchanges a one-time code for the mapped ops username.
func (a *Authenticator) ConsumeWebHandoff(code string) (string, bool) {
	username, _, ok := a.ConsumeWebHandoffWithTarget(code)
	return username, ok
}

// ConsumeWebHandoffWithTarget retains the old helper contract for callers and tests.
func (a *Authenticator) ConsumeWebHandoffWithTarget(code string) (string, string, bool) {
	username, target, _, _, ok := a.ConsumeWebSession(code)
	return username, target, ok
}

// ConsumeWebSession revalidates the originating session and issues a separately scoped,
// revocable WebView credential. In the legacy test-only mode cookie is empty.
func (a *Authenticator) ConsumeWebSession(code string) (username, target, cookie string, expiry time.Time, ok bool) {
	if a == nil || strings.TrimSpace(code) == "" {
		return
	}
	code = strings.TrimSpace(code)
	a.handoffMu.Lock()
	handoff, found := a.handoffs[code]
	if found {
		delete(a.handoffs, code)
	}
	a.handoffMu.Unlock()
	if !found || !time.Now().Before(handoff.expiresAt) {
		return
	}
	if a.managed != nil {
		user, web, exp, valid := a.managed.webSession(handoff.token)
		if !valid {
			return
		}
		return user, handoff.target, "dt."+web, exp, true
	}
	user, valid := a.verify(handoff.token)
	if !valid || user != handoff.username {
		return
	}
	return user, handoff.target, "", time.Time{}, true
}

// VerifyWebCookie accepts only the WebView scope, never a native Bearer token.
func (a *Authenticator) VerifyWebCookie(cookie string) (string, bool) {
	if a == nil || a.managed == nil || !strings.HasPrefix(cookie, "dt.") {
		return "", false
	}
	return a.managed.verify(strings.TrimPrefix(cookie, "dt."), "web")
}

func (a *Authenticator) sign(username, userID string, expiresAt time.Time) string {
	payload := strings.Join([]string{username, userID, strconv.FormatInt(expiresAt.Unix(), 10)}, "\x00")
	encoded := base64.RawURLEncoding.EncodeToString([]byte(payload))
	mac := hmac.New(sha256.New, a.sessionKey)
	_, _ = mac.Write([]byte(encoded))
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encoded + "." + signature
}

func (a *Authenticator) verify(token string) (string, bool) {
	if a.managed != nil {
		return a.managed.verify(token, "native")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return "", false
	}
	mac := hmac.New(sha256.New, a.sessionKey)
	_, _ = mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	actual, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(expected, actual) {
		return "", false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}
	fields := strings.Split(string(payload), "\x00")
	if len(fields) != 3 {
		return "", false
	}
	expiresAt, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || time.Now().Unix() >= expiresAt {
		return "", false
	}
	if fields[0] == "" || a.userMap[fields[1]] != fields[0] {
		return "", false
	}
	return fields[0], true
}

func (a *Authenticator) requestJSON(ctx context.Context, method, url string, body any, accessToken string, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if accessToken != "" {
		req.Header.Set("x-acs-dingtalk-access-token", accessToken)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		// Never retain a DingTalk response body or a URL containing access_token.
		return &upstreamStatusError{Status: resp.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func parseUserMap(raw string) (map[string]string, error) {
	if raw == "" {
		return nil, nil
	}
	out := map[string]string{}
	if strings.HasPrefix(raw, "{") {
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, fmt.Errorf("parse OPS_DINGTALK_USER_MAP: %w", err)
		}
		return out, nil
	}
	for _, item := range strings.Split(raw, ",") {
		parts := strings.SplitN(strings.TrimSpace(item), "=", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			return nil, fmt.Errorf("parse OPS_DINGTALK_USER_MAP item %q, expected ding_user_id=ops_username", item)
		}
		out[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}
	return out, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
