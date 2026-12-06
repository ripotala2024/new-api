package dingtalk

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const NS = "dingtalk"

const (
	StatePending = "pending"
	StateApproved = "approved"
	StateRejected = "rejected"
	StateRevoked = "revoked"
)

var (
	ErrPendingApproval = errors.New("binding pending approval")
	ErrBindingBlocked = errors.New("binding rejected or revoked")
	ErrAccountDisabled = errors.New("bound account disabled or deleted")
	ErrInvalidChange = errors.New("invalid management request")
	ErrConflict = errors.New("management conflict")
	ErrUnavailable = errors.New("managed DingTalk configuration unavailable")
)

// Migrations uses an independent SQLite namespace. The snapshot contains encrypted credentials,
// keyring and bindings; admin changes and their audit record commit in one transaction.
func Migrations() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS dt_state (id INTEGER PRIMARY KEY CHECK(id=1), sealed BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS dt_audit (id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER NOT NULL, actor TEXT NOT NULL, action TEXT NOT NULL, detail TEXT NOT NULL)`,
	}
}

type Binding struct {
	UserID string `json:"user_id"`
	UnionID string `json:"union_id"`
	Name string `json:"name"`
	State string `json:"state"`
	Username string `json:"username"`
	AccountID int64 `json:"account_id"`
	Revision int64 `json:"revision"`
	SuggestedUsername string `json:"suggested_username"`
	RequestedAt int64 `json:"requested_at"`
	UpdatedAt int64 `json:"updated_at"`
	ApprovedBy string `json:"approved_by"`
}

type keyVersion struct {
	Version int64
	Key []byte
	ValidUntil int64
}

type managedState struct {
	AppKey string
	AppSecret string
	Enabled bool
	SessionHours int
	ConfigRevision int64
	NextRevision int64
	Current keyVersion
	Previous *keyVersion
	Bindings map[string]Binding
	LegacyHints map[string]string
}

type ManagementAudit struct {
	TS int64 `json:"ts"`
	Actor string `json:"actor"`
	Action string `json:"action"`
	Detail string `json:"detail"`
}

type SettingsView struct {
	Audit []ManagementAudit `json:"audit"`
	AppKey string `json:"app_key"`
	HasAppSecret bool `json:"has_app_secret"`
	Enabled bool `json:"enabled"`
	SessionHours int `json:"session_hours"`
	KeyVersion int64 `json:"key_version"`
	KeyFingerprint string `json:"key_fingerprint"`
	PreviousValidUntil int64 `json:"previous_valid_until"`
	Bindings []Binding `json:"bindings"`
}

type SettingsUpdate struct {
	AppKey string `json:"app_key"`
	AppSecret string `json:"app_secret"`
	Enabled bool `json:"enabled"`
	SessionHours int `json:"session_hours"`
}

type BindingChange struct {
	UserID string `json:"user_id"`
	Action string `json:"action"`
	Username string `json:"username"`
	Revision int64 `json:"revision"`
}

type managedStore struct {
	mu sync.Mutex
	db *sql.DB
	aead cipher.AEAD
	state managedState
	client *http.Client
	apiBaseURL string
	userInfoBaseURL string
	identityClient *Authenticator
	// Returns an active, stable ops account ID; bootstrap superadmin is never bindable.
	lookup func(string) (int64, bool)
}

// NewManaged imports application credentials only when no database state exists.
// Legacy env mappings become approval suggestions, never automatically granted access.
func NewManaged(db *sql.DB, secret []byte, client *http.Client, lookup func(string) (int64, bool)) (*Authenticator, error) {
	if db == nil || len(secret) < 32 || lookup == nil {
		return nil, ErrUnavailable
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte("ops-site/dingtalk/config/v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil { return nil, err }
	aead, err := cipher.NewGCM(block)
	if err != nil { return nil, err }
	if client == nil { client = &http.Client{Timeout: 15*time.Second} }
	m := &managedStore{
		db: db, aead: aead, client: client, lookup: lookup,
		apiBaseURL: envOr("OPS_DINGTALK_API_BASE_URL", defaultAPIBaseURL),
		userInfoBaseURL: envOr("OPS_DINGTALK_USERINFO_BASE_URL", defaultUserInfoBaseURL),
	}
	var sealed []byte
	err = db.QueryRow("SELECT sealed FROM dt_state WHERE id=1").Scan(&sealed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		key, keyErr := randomKey(1)
		if keyErr != nil { return nil, keyErr }
		hints, mapErr := parseUserMap(strings.TrimSpace(os.Getenv("OPS_DINGTALK_USER_MAP")))
		if mapErr != nil { return nil, ErrInvalidChange }
		appKey := strings.TrimSpace(os.Getenv("OPS_DINGTALK_CLIENT_ID"))
		appSecret := strings.TrimSpace(os.Getenv("OPS_DINGTALK_CLIENT_SECRET"))
		if (appKey == "") != (appSecret == "") { return nil, ErrNotConfigured }
		initial := managedState{
			AppKey: appKey, AppSecret: appSecret, Enabled: appKey != "",
			SessionHours: 12, Current: key, ConfigRevision: 1,
			Bindings: map[string]Binding{}, LegacyHints: hints,
		}
		if err = m.save(initial, "system", "initialize", "generated independent signing key; env mappings are approval hints"); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if len(sealed) < aead.NonceSize() { return nil, ErrUnavailable }
		plain, openErr := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte("dt_state:v1"))
		if openErr != nil || json.Unmarshal(plain, &m.state) != nil ||
			len(m.state.Current.Key) != 32 || m.state.SessionHours < 1 || m.state.SessionHours > 24 || m.state.Bindings == nil {
			return nil, ErrUnavailable
		}
	}
	m.refreshIdentityClient()
	return &Authenticator{managed: m, handoffs: make(map[string]webHandoff)}, nil
}

func randomKey(version int64) (keyVersion, error) {
	key := make([]byte, 32)
	_, err := rand.Read(key)
	return keyVersion{Version: version, Key: key}, err
}

// save is called under m.mu after construction. State is replaced only after DB commit.
func (m *managedStore) save(next managedState, actor, action, detail string) error {
	plain, err := json.Marshal(next)
	if err != nil { return err }
	nonce := make([]byte, m.aead.NonceSize())
	if _, err = rand.Read(nonce); err != nil { return err }
	sealed := m.aead.Seal(nonce, nonce, plain, []byte("dt_state:v1"))
	tx, err := m.db.Begin()
	if err != nil { return err }
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO dt_state(id,sealed) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET sealed=excluded.sealed", sealed); err != nil {
		return err
	}
	if actor != "" {
		if _, err = tx.Exec("INSERT INTO dt_audit(ts,actor,action,detail) VALUES(?,?,?,?)", time.Now().Unix(), actor, action, detail); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil { return err }
	m.state = next
	return nil
}

func cloneState(state managedState) managedState {
	next := state
	next.Bindings = make(map[string]Binding, len(state.Bindings))
	for k,v := range state.Bindings { next.Bindings[k] = v }
	return next
}

func (m *managedStore) refreshIdentityClient() {
	m.identityClient = nil
	if m.state.Enabled && m.state.AppKey != "" && m.state.AppSecret != "" {
		m.identityClient = &Authenticator{
			client: m.client, clientID: m.state.AppKey, clientSecret: m.state.AppSecret,
			apiBaseURL: strings.TrimRight(m.apiBaseURL, "/"), userInfoBaseURL: strings.TrimRight(m.userInfoBaseURL, "/"),
		}
	}
}

func (a *Authenticator) IsManaged() bool {
	return a != nil && a.managed != nil
}

func (a *Authenticator) Settings() (SettingsView, error) {
	if a == nil || a.managed == nil { return SettingsView{}, ErrUnavailable }
	m := a.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.state
	sum := sha256.Sum256(state.Current.Key)
	view := SettingsView{
		AppKey: state.AppKey, HasAppSecret: state.AppSecret != "", Enabled: state.Enabled,
		SessionHours: state.SessionHours, KeyVersion: state.Current.Version,
		KeyFingerprint: hex.EncodeToString(sum[:8]), Bindings: make([]Binding,0,len(state.Bindings)),
	}
	if state.Previous != nil && state.Previous.ValidUntil > time.Now().Unix() {
		view.PreviousValidUntil = state.Previous.ValidUntil
	}
	for _, binding := range state.Bindings { view.Bindings = append(view.Bindings, binding) }
	sort.Slice(view.Bindings, func(i,j int) bool {
		if view.Bindings[i].UpdatedAt == view.Bindings[j].UpdatedAt { return view.Bindings[i].UserID < view.Bindings[j].UserID }
		return view.Bindings[i].UpdatedAt > view.Bindings[j].UpdatedAt
	})
	view.Audit = []ManagementAudit{}
	rows, err := m.db.Query("SELECT ts,actor,action,detail FROM dt_audit ORDER BY id DESC LIMIT 50")
	if err != nil { return SettingsView{},err }
	defer rows.Close()
	for rows.Next() {
		var entry ManagementAudit
		if err := rows.Scan(&entry.TS,&entry.Actor,&entry.Action,&entry.Detail); err != nil { return SettingsView{},err }
		view.Audit=append(view.Audit,entry)
	}
	return view,rows.Err()
}

// UpdateSettings replaces credentials only when explicitly supplied. Changing AppKey requires
// fresh approval because corporate user IDs are scoped to an enterprise application.
func (a *Authenticator) UpdateSettings(actor string, input SettingsUpdate) error {
	if a == nil || a.managed == nil { return ErrUnavailable }
	m := a.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	input.AppKey = strings.TrimSpace(input.AppKey)
	input.AppSecret = strings.TrimSpace(input.AppSecret)
	if input.SessionHours < 1 || input.SessionHours > 24 || len(input.AppKey)>512 || len(input.AppSecret)>2048 {
		return ErrInvalidChange
	}
	next := cloneState(m.state)
	appChanged := next.AppKey != input.AppKey
	secret := input.AppSecret
	if secret == "" && !appChanged { secret = next.AppSecret }
	if (input.AppKey == "") != (secret == "") || (input.Enabled && input.AppKey == "") { return ErrInvalidChange }
	credentialsChanged := appChanged || next.AppSecret != secret
	changed := credentialsChanged || next.Enabled != input.Enabled || next.SessionHours != input.SessionHours
	if !changed { return nil }
	next.AppKey, next.AppSecret, next.Enabled, next.SessionHours = input.AppKey, secret, input.Enabled, input.SessionHours
	next.ConfigRevision++
	if appChanged {
		next.Bindings = map[string]Binding{}
		next.LegacyHints = nil
	}
	// Any credential replacement, disable/enable or TTL change invalidates existing native/WebView sessions.
	key, err := randomKey(next.Current.Version+1)
	if err != nil { return err }
	next.Current, next.Previous = key,nil
	if err = m.save(next, actor, "settings", fmt.Sprintf("settings updated; key v%d; existing sessions invalidated",next.Current.Version)); err != nil { return err }
	m.refreshIdentityClient()
	return nil
}

// RotateKey permits a bounded overlap with one previous key; a forced rotation removes both old keys.
func (a *Authenticator) RotateKey(actor string, graceMinutes int) error {
	if a == nil || a.managed == nil { return ErrUnavailable }
	if graceMinutes < 0 || graceMinutes > 120 { return ErrInvalidChange }
	m := a.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	next := cloneState(m.state)
	if graceMinutes > 0 && next.Previous != nil && next.Previous.ValidUntil > time.Now().Unix() {
		return ErrConflict
	}
	key, err := randomKey(next.Current.Version+1)
	if err != nil { return err }
	next.Previous = nil
	if graceMinutes > 0 {
		previous := next.Current
		previous.ValidUntil = time.Now().Add(time.Duration(graceMinutes)*time.Minute).Unix()
		next.Previous = &previous
	}
	next.Current = key
	detail := fmt.Sprintf("key v%d -> v%d; grace %d minutes",m.state.Current.Version,next.Current.Version,graceMinutes)
	return m.save(next,actor,"rotate",detail)
}

// ChangeBinding uses a revision precondition so simultaneous or stale approvals cannot overwrite each other.
func (a *Authenticator) ChangeBinding(actor string, input BindingChange) error {
	if a == nil || a.managed == nil { return ErrUnavailable }
	m := a.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	next := cloneState(m.state)
	binding, found := next.Bindings[input.UserID]
	if !found || binding.Revision != input.Revision { return ErrConflict }
	switch input.Action {
	case "approve":
		if binding.State != StatePending { return ErrConflict }
		id, ok := m.lookup(strings.TrimSpace(input.Username))
		if !ok || id <= 0 { return ErrInvalidChange }
		for _, other := range next.Bindings {
			if other.State == StateApproved && other.AccountID == id { return ErrConflict }
		}
		binding.State, binding.Username, binding.AccountID, binding.ApprovedBy = StateApproved, strings.TrimSpace(input.Username), id, actor
	case "reject":
		if binding.State != StatePending { return ErrConflict }
		binding.State = StateRejected
	case "revoke":
		if binding.State != StateApproved { return ErrConflict }
		binding.State = StateRevoked
	case "reopen":
		if binding.State != StateRevoked && binding.State != StateRejected { return ErrConflict }
		binding.State, binding.Username, binding.AccountID, binding.ApprovedBy = StatePending, "", 0, ""
		binding.RequestedAt = time.Now().Unix()
	default:
		return ErrInvalidChange
	}
	next.NextRevision++
	binding.Revision, binding.UpdatedAt = next.NextRevision,time.Now().Unix()
	next.Bindings[binding.UserID] = binding
	return m.save(next,actor,input.Action,binding.UserID+" -> "+binding.Username)
}

// RevokeAccount is invoked before disabling/deleting an ops user. Re-enabling the account
// later does not resurrect an old binding or session. A failed write prevents the admin action.
func (a *Authenticator) RevokeAccount(actor string, accountID int64) error {
	if a == nil || a.managed == nil { return nil }
	m := a.managed
	m.mu.Lock()
	defer m.mu.Unlock()
	next := cloneState(m.state)
	changed := false
	for id,binding := range next.Bindings {
		if binding.State == StateApproved && binding.AccountID == accountID {
			next.NextRevision++
			binding.State,binding.Revision,binding.UpdatedAt = StateRevoked,next.NextRevision,time.Now().Unix()
			next.Bindings[id] = binding
			changed = true
		}
	}
	if !changed { return nil }
	return m.save(next,actor,"account_revoked",fmt.Sprintf("ops account %d disabled or deleted",accountID))
}

func (m *managedStore) login(ctx context.Context, code string) (LoginResult,error) {
	m.mu.Lock()
	client, configRevision := m.identityClient, m.state.ConfigRevision
	m.mu.Unlock()
	if client == nil { return LoginResult{},ErrNotConfigured }
	identity,err := client.exchangeIdentity(ctx,code)
	if err != nil { return LoginResult{},err }
	if identity.UserID=="" || len(identity.UserID)>256 || len(identity.UnionID)>256 || len(identity.Name)>512 {
		return LoginResult{},ErrUnmappedUser
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.ConfigRevision != configRevision || m.identityClient != client { return LoginResult{},ErrNotConfigured }
	binding,found := m.state.Bindings[identity.UserID]
	if !found {
		if len(m.state.Bindings)>=5000 { return LoginResult{}, &LoginFailure{Stage:"approval_store", Code:"binding_capacity"} }
		next := cloneState(m.state)
		next.NextRevision++
		binding = Binding{
			UserID:identity.UserID,UnionID:identity.UnionID,Name:identity.Name,State:StatePending,
			Revision:next.NextRevision,RequestedAt:time.Now().Unix(),UpdatedAt:time.Now().Unix(),
			SuggestedUsername:firstNonEmpty(next.LegacyHints[identity.UserID],next.LegacyHints[identity.UnionID]),
		}
		next.Bindings[binding.UserID]=binding
		if err=m.save(next,"system","request",binding.UserID); err!=nil { return LoginResult{}, &LoginFailure{Stage:"approval_store", Code:"binding_store_failed"} }
		return LoginResult{},ErrPendingApproval
	}
	if binding.UnionID!="" && identity.UnionID!="" && binding.UnionID!=identity.UnionID { return LoginResult{},ErrBindingBlocked }
	if binding.State==StatePending { return LoginResult{},ErrPendingApproval }
	if binding.State!=StateApproved { return LoginResult{},ErrBindingBlocked }
	if id,ok:=m.lookup(binding.Username); !ok || id!=binding.AccountID { return LoginResult{},ErrAccountDisabled }
	expiry := time.Now().Add(time.Duration(m.state.SessionHours)*time.Hour)
	return LoginResult{
		Token:signManaged(m.state.Current,binding,"native",expiry),
		ExpiresIn:int64(time.Until(expiry).Seconds()),Username:binding.Username,UserID:binding.UserID,
	},nil
}

type sessionClaims struct {
	Version int64 `json:"v"`
	UserID string `json:"u"`
	Revision int64 `json:"r"`
	Kind string `json:"k"`
	Expires int64 `json:"e"`
}

func signManaged(key keyVersion,binding Binding,kind string,expiry time.Time) string {
	raw,_:=json.Marshal(sessionClaims{key.Version,binding.UserID,binding.Revision,kind,expiry.Unix()})
	payload:=base64.RawURLEncoding.EncodeToString(raw)
	mac:=hmac.New(sha256.New,key.Key)
	_,_=mac.Write([]byte(payload))
	return payload+"."+base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// verifyLocked checks kind, expiration, signing generation and current binding/account identity.
func (m *managedStore) verifyLocked(token,kind string) (Binding,time.Time,bool) {
	invalid:=Binding{}
	if !m.state.Enabled || len(token)>4096 { return invalid,time.Time{},false }
	parts:=strings.Split(token,".")
	if len(parts)!=2 { return invalid,time.Time{},false }
	raw,err:=base64.RawURLEncoding.DecodeString(parts[0])
	if err!=nil { return invalid,time.Time{},false }
	var claims sessionClaims
	if json.Unmarshal(raw,&claims)!=nil || claims.Kind!=kind || claims.Expires<=time.Now().Unix() {
		return invalid,time.Time{},false
	}
	key:=m.state.Current
	if claims.Version!=key.Version {
		if m.state.Previous==nil || claims.Version!=m.state.Previous.Version || m.state.Previous.ValidUntil<=time.Now().Unix() {
			return invalid,time.Time{},false
		}
		key=*m.state.Previous
	}
	sig,err:=base64.RawURLEncoding.DecodeString(parts[1])
	mac:=hmac.New(sha256.New,key.Key)
	_,_=mac.Write([]byte(parts[0]))
	if err!=nil || !hmac.Equal(sig,mac.Sum(nil)) { return invalid,time.Time{},false }
	binding,ok:=m.state.Bindings[claims.UserID]
	if !ok || binding.State!=StateApproved || binding.Revision!=claims.Revision { return invalid,time.Time{},false }
	if id,active:=m.lookup(binding.Username); !active || id!=binding.AccountID { return invalid,time.Time{},false }
	expiry := claims.Expires
	// Exchanging a token signed by the previous key must not extend its grace period.
	if key.Version != m.state.Current.Version && key.ValidUntil < expiry {
		expiry = key.ValidUntil
	}
	return binding,time.Unix(expiry,0),true
}

func (m *managedStore) verify(token,kind string) (string,bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	binding,_,ok:=m.verifyLocked(token,kind)
	return binding.Username,ok
}

func (m *managedStore) webSession(native string) (string,string,time.Time,bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	binding,expiry,ok:=m.verifyLocked(native,"native")
	if !ok { return "","",time.Time{},false }
	return binding.Username,signManaged(m.state.Current,binding,"web",expiry),expiry,true
}
