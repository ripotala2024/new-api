package mirror

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/QuantumNous/new-api/analytics-site/internal/config"
)

const apiPrefix = "/api/analytics/v1"

type Options struct {
	Mode, Root, Listen, RedisURL, RedisNamespace, AdminPassword string
 EnvironmentName string
 ResourceStrategy resourceStrategy
	Source                                                      Source
	CCHMirrorEnabled                                           bool
	CCHSource                                                   CCHSource
	CCHMirrorBatch                                              int
	CCHMirrorInterval                                           time.Duration
	InsecureHTTP                                                bool
	InitialDays, HistoryDays                                    int
	Currency                                                    Currency
	Backup                                                      BackupConfig
 SelfRanking SelfRankingConfig
 Embed EmbedConfig
 LogCompat LogCompatConfig
 RestoreControlDir string
 RestoreAutoControl bool
 Runtime *runtimeConfig
 CachePolicy runtimeCachePolicy
 CatchupBatch int
 CatchupIO int64
 PGMaintenance pgMaintenanceConfig
 SnapshotGC snapshotGCConfig
 // Version is the build version of the executable, not an environment setting.
 Version string
}

func envInt(name string,fallback,min,max int)(int,error){return envIntFrom(os.Getenv,name,fallback,min,max)}
func envIntFrom(get func(string)string,name string, fallback, min, max int) (int, error) {
	s := get(name)
	if s == "" {
		return fallback, nil
	}
	n, e := strconv.Atoi(s)
	if e != nil || n < min || n > max {
		return 0, fmt.Errorf("invalid %s", name)
	}
	return n, nil
}
func ReadOptions()(Options,error){return readOptionsFrom(os.Getenv)}
func readOptionsFrom(get func(string)string) (Options, error) {
	cchSite := get("ANALYTICS_CCH_LOCAL_SITE"); if cchSite == "" { cchSite = get("ANALYTICS_LOCAL_SITE") }
	cchSource := CCHSource{DSN: get("ANALYTICS_CCH_MIRROR_PG_DSN"), LocalSite: cchSite}
	o := Options{Mode: get("ANALYTICS_MODE"), Root: get("ANALYTICS_DATA_DIR"), Listen: get("ANALYTICS_LISTEN"), RedisURL: get("ANALYTICS_REDIS_URL"), RedisNamespace: get("ANALYTICS_REDIS_NAMESPACE"), AdminPassword: get("ANALYTICS_ADMIN_PASSWORD"), InsecureHTTP: get("ANALYTICS_INSECURE_HTTP") == "1", Source: Source{DSN: get("ANALYTICS_MIRROR_PG_DSN"), LocalSite: get("ANALYTICS_LOCAL_SITE"), IncludeText: get("ANALYTICS_INCLUDE_LOG_TEXT") == "1"}, CCHMirrorEnabled: get("ANALYTICS_CCH_MIRROR_ENABLED") == "1", CCHSource: cchSource}
 var strategyErr error
 o.ResourceStrategy,strategyErr=parseResourceStrategy(get(resourceStrategyKey));if strategyErr!=nil{return o,strategyErr}
 o.EnvironmentName=strings.TrimSpace(get("ANALYTICS_ENVIRONMENT_NAME"))
 if len([]rune(o.EnvironmentName))>80||strings.ContainsAny(o.EnvironmentName,"\x00\r\n"){return o,errors.New("invalid ANALYTICS_ENVIRONMENT_NAME")}
	if o.Root == "" {
		o.Root = "/data"
	}
	if o.Listen == "" {
		o.Listen = ":3004"
	}
	if o.Mode != "demo" && o.Mode != "mirror" {
		return o, errors.New("set ANALYTICS_MODE=demo or mirror explicitly")
	}
	if o.Mode == "mirror" {
		if get("ANALYTICS_MIRROR_ACK") != "isolated-readonly" {
			return o, errors.New("explicit isolated mirror acknowledgement required")
		}
		if e := o.Source.Validate(); e != nil {
			return o, e
		}
		if o.CCHMirrorEnabled {
			if e := o.CCHSource.Validate(); e != nil { return o, e }
			var cchErr error
			o.CCHMirrorBatch, cchErr = envIntFrom(get, "ANALYTICS_CCH_MIRROR_BATCH_SIZE", 500, 1, MaxBatchRows)
			if cchErr != nil { return o, cchErr }
			var seconds int
			seconds, cchErr = envIntFrom(get, "ANALYTICS_CCH_MIRROR_INTERVAL_SECONDS", 60, 10, 3600)
			if cchErr != nil { return o, cchErr }
			o.CCHMirrorInterval = time.Duration(seconds) * time.Second
		} else {
			o.CCHMirrorBatch = 500
			o.CCHMirrorInterval = 60 * time.Second
		}
	}
	if len(o.AdminPassword) < 16 || o.RedisURL == "" || o.RedisNamespace == "" {
		return o, errors.New("admin password >=16 chars and dedicated Redis URL/namespace required")
	}
	var e error
	o.InitialDays, e = envIntFrom(get,"ANALYTICS_INITIAL_DAYS", 30, 1, 365)
	if e != nil {
		return o, e
	}
	o.HistoryDays, e = envIntFrom(get,"ANALYTICS_HISTORY_SCAN_DAYS", 30, 1, 365)
	if e != nil {
		return o, e
	}
	o.Currency = Currency{QuotaPerUnit: 500000, Rate: 6.9, Symbol: "¥"}
	for name, target := range map[string]*float64{"ANALYTICS_QUOTA_PER_UNIT": &o.Currency.QuotaPerUnit, "ANALYTICS_CURRENCY_RATE": &o.Currency.Rate} {
		if raw := get(name); raw != "" {
			v, e := strconv.ParseFloat(raw, 64)
			if e != nil || !(v > 0) || v > 1e12 || (name == "ANALYTICS_CURRENCY_RATE" && !validRate(v)) {
				return o, fmt.Errorf("invalid %s", name)
			}
			*target = v
		}
	}

	backup, err := loadBackupConfigFrom(get)
	if err != nil {
		return o, err
	}
	o.Backup = backup
 if o.Mode=="mirror"{raw:=get("ANALYTICS_RESTORE_CONTROL_DIR");o.RestoreControlDir=mirrorRestoreControl(o.Root,raw);o.RestoreAutoControl=automaticMirrorControl(raw)}
 customerGet:=get
 if enabled:=get(customerAPIEnabled);enabled!=""{
  if enabled!="0"&&enabled!="1"{return o,fmt.Errorf("invalid %s",customerAPIEnabled)}
  customerGet=func(key string)string{if shared:=sharedCustomerAPIKey(key);shared!=""{return get(shared)};return get(key)}
 }
 o.SelfRanking,err=readSelfRankingConfigFrom(customerGet,o.Mode,o.Source.LocalSite)
 if err!=nil{return o,err}
 o.LogCompat,err=readLogCompatConfigFrom(customerGet,o.Mode,o.Source.LocalSite);if err!=nil{return o,err}
 o.CachePolicy,err=readRuntimeCachePolicy(get);if err!=nil{return o,err}
 o.PGMaintenance,err=readPGMaintenanceConfig(get,o.Mode);if err!=nil{return o,err}
 o.SnapshotGC,err=readSnapshotGCConfig(get);if err!=nil{return o,err}
 o.CatchupBatch,err=envIntFrom(get,"ANALYTICS_CATCHUP_BATCH_SIZE",defaultBulkBatchSize,1,MaxBatchRows);if err!=nil{return o,err}
 rate,err:=envIntFrom(get,"ANALYTICS_CATCHUP_IO_BYTES_PER_SEC",int(defaultCatchupIO),1000000,16000000);if err!=nil{return o,err};o.CatchupIO=int64(rate)
	return o, nil
}

type storedQuery struct {
	Q       Query
	Expires time.Time
}
type Server struct {
	opt          Options
	currencyMu   sync.RWMutex
	rate         float64
	store        *Store
	syncer       *Syncer
	cchMirror    *CCHMirror
	cache        *ResultCache
	secret       [32]byte
 embedLastAccepted atomic.Int64
 embedIssueMu sync.Mutex
 embedIssueWindow time.Time
 embedIssueCount int
 embedIssueBusy bool
	queriesMu    sync.Mutex
	queries      map[string]storedQuery
	loginMu      sync.Mutex
	failures     int
	loginWindow  time.Time
	warm         chan Manifest
 warmControl dailyWarmControl
 warmGuard *warmResourceGuard
	resourceMu   sync.Mutex
	lastResource ResourceSample
	storageMu sync.Mutex
	lastStorage StorageInfo
 snapshotGC *snapshotGCController
 traffic *trafficService
	backups      backupGate
 pgHealthMu sync.Mutex
 pgHealthLast atomic.Pointer[pgHealthReport]
 pgMaint *pgMaintenance
 errLogs *errorGovernance
 errorAttribution *errorAttributionService
 errorAlerts *errorAlertService
 jobs *QueryJobs
 selfRanking *selfRankingService
 logCompat *selfRankingService
 customerMetrics [2]customerAPIMetrics
 selfStore *Store
 billService *AnalyticsBillService
 logExports *LogExportService
 selfJobs *QueryJobs
	mux          *http.ServeMux
	jobContext context.Context
 kube *kubeConfigClient
 kubeError string
 kubeRestartMu sync.RWMutex
 kubeRestarting atomic.Bool
}

func NewServer(o Options, store *Store, syncer *Syncer, cache *ResultCache, assets fs.FS) (*Server, error) {
	s := &Server{opt: o, rate: o.Currency.Rate, store: store, syncer: syncer, cache: cache, queries: map[string]storedQuery{}, warm: make(chan Manifest, 1), mux: http.NewServeMux(), jobContext: context.Background()}
 if o.Runtime==nil{
	if b, e := os.ReadFile(filepath.Join(store.Root, "currency.json")); e == nil {
		var cfg displayCurrency
		if json.Unmarshal(b, &cfg) != nil || !validRate(cfg.Rate) {
			return nil, errors.New("invalid persisted display exchange rate")
		}
		s.rate = cfg.Rate
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
 }
 if cache!=nil&&o.CachePolicy.HistoryTTL>0{cache.setPolicy(o.CachePolicy)}
	if _, e := rand.Read(s.secret[:]); e != nil {
		return nil, e
	}
	s.jobs=NewQueryJobs()
 s.jobs.gcScope=store.beginGCScope
 s.snapshotGC=newSnapshotGCController(o.SnapshotGC)
 if o.Mode=="mirror"{s.traffic=newTrafficService(o.Source)}
 if syncer!=nil{syncer.mu.Lock();syncer.beforeSync=s.jobs.stopWarm;syncer.mu.Unlock()}
	billService, err := NewAnalyticsBillService(store)
	if err != nil {
		return nil, err
	}
	s.billService = billService
 logExports,err:=NewLogExportService(store);if err!=nil{return nil,err};s.logExports=logExports
 if o.SelfRanking.Enabled{
  var err error;s.selfRanking,err=newSelfRankingService(o.SelfRanking,o.Mode,o.Source);if err!=nil{return nil,err}
  s.selfStore,err=newCustomerReadLane(store,o.SelfRanking.Budget);if err!=nil{return nil,err}
  s.selfJobs=NewQueryJobs()
  s.selfJobs.gcScope=store.beginGCScope
 }
 if o.LogCompat.Enabled{var err error;s.logCompat,err=newSelfRankingService(o.LogCompat.Auth,o.Mode,o.Source);if err!=nil{return nil,err}}
 if e:=s.initPGMaintenance();e!=nil{return nil,e}
 if e:=s.initErrorGovernance();e!=nil{return nil,e}
 if s.errLogs!=nil{
  s.errorAttribution=newErrorAttributionService()
  if source,e:=s.opt.Source.Identity();e==nil{s.errorAlerts=newErrorAlertService(s.errLogs.dir,source)}
 }
 s.kube,err=newKubeConfigClient();if err!=nil{s.kubeError=err.Error()}
 s.routes(assets)
	return s, nil
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]any{"error": code})
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 32*1024)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	if e := d.Decode(new(any)); e != io.EOF {
		return errors.New("trailing request data")
	}
	return nil
}
func (s *Server) session() string {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	value := strconv.FormatInt(time.Now().Add(8*time.Hour).Unix(), 10) + "." + hex.EncodeToString(nonce[:])
	h := hmac.New(sha256.New, s.secret[:])
	h.Write([]byte(value))
	return value + "." + base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
func (s *Server) authenticated(r *http.Request) bool {
	c, e := r.Cookie("analytics_session")
	if e != nil {
		return false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 {
		return false
	}
	expiry, e := strconv.ParseInt(parts[0], 10, 64)
	if e != nil || expiry < time.Now().Unix() {
		return false
	}
	provided, e := base64.RawURLEncoding.DecodeString(parts[2])
	if e != nil {
		return false
	}
	h := hmac.New(sha256.New, s.secret[:])
	h.Write([]byte(parts[0] + "." + parts[1]))
	return hmac.Equal(provided, h.Sum(nil))
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Analytics-Action") != "1" {
		fail(w, 403, "ACTION_HEADER_REQUIRED")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if decode(w, r, &body) != nil {
		fail(w, 400, "INVALID_LOGIN")
		return
	}
	s.loginMu.Lock()
	if time.Since(s.loginWindow) > time.Minute {
		s.loginWindow = time.Now()
		s.failures = 0
	}
	if s.failures >= 5 {
		s.loginMu.Unlock()
		fail(w, 429, "LOGIN_RATE_LIMIT")
		return
	}
	a, b := sha256.Sum256([]byte(body.Password)), sha256.Sum256([]byte(s.opt.AdminPassword))
	if subtle.ConstantTimeCompare(a[:], b[:]) != 1 {
		s.failures++
		s.loginMu.Unlock()
		fail(w, 401, "INVALID_CREDENTIAL")
		return
	}
	s.failures = 0
	s.loginMu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "analytics_session", Value: s.session(), Path: "/", HttpOnly: true, Secure: !s.opt.InsecureHTTP, SameSite: http.SameSiteStrictMode, MaxAge: 8 * 3600})
	writeJSON(w, 200, map[string]any{"role": "admin"})
}
func (s *Server) auth(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
  // An explicit embedded request never inherits a standalone admin
  // session, even if the browser happens to possess both credentials.
  if embeddedRequested(r){
   if !s.embeddedAuthenticated(r){fail(w,401,"LOGIN_REQUIRED");return}
   if s.embeddedErrorAlertDelivery(r){
    if !embeddedErrorAlertDeliveryRouteAllowed(r){fail(w,403,"EMBED_READ_ONLY");return}
   }else if s.embeddedErrorOverview(r){
    if !embeddedErrorOverviewRouteAllowed(r){fail(w,403,"EMBED_READ_ONLY");return}
   }else if s.embeddedErrorGovernance(r){
    if !embeddedErrorGovernanceRouteAllowed(r){fail(w,403,"EMBED_READ_ONLY");return}
   }else if !embeddedRouteAllowed(r)&&!(embeddedBillWrite(s,r)&&embeddedBillMutation(r)){fail(w,403,"EMBED_READ_ONLY");return}
  }else if !s.authenticated(r){fail(w,401,"LOGIN_REQUIRED");return}
		if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-Analytics-Action") != "1" {
			fail(w, 403, "ACTION_HEADER_REQUIRED")
			return
		}
		fn(w, r)
	}
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
 // Protect snapshot selection before any HTTP handler reads Current/Version.
 // Probe and static routes do not read immutable files.
 if strings.HasPrefix(r.URL.Path,"/api/"){release:=s.store.beginGCScope("");defer release()}
 // A successful self-restart fences further work while the Pod terminates.
 if s.kube!=nil&&r.URL.Path!="/healthz"&&r.URL.Path!=apiPrefix+"/admin/config/k3s/restart"{
  if s.kubeRestarting.Load()||!s.kubeRestartMu.TryRLock(){fail(w,503,"K3S_RESTART_PENDING");return}
  defer s.kubeRestartMu.RUnlock()
  if s.kubeRestarting.Load(){fail(w,503,"K3S_RESTART_PENDING");return}
 }
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	ancestors:="'none'"
 if parent:=s.embedFrameParent(r);parent!=""{ancestors=parent;w.Header().Del("X-Frame-Options")}
 w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; frame-ancestors "+ancestors+"; base-uri 'self'; form-action 'self'")
	s.mux.ServeHTTP(w, r)
}
func (s *Server) routes(assets fs.FS) {
	m := s.mux
 // Independent legacy user route; never use Portal administrator authentication.
 m.HandleFunc("GET /api/log/self/ranking",s.observeCustomerAPI(0,s.serveSelfRanking))
 m.HandleFunc("GET /api/log/{$}",s.observeCustomerAPI(1,s.serveLogCompat))
 m.HandleFunc("GET "+apiPrefix+"/admin/customer-api",s.auth(s.customerAPIStatus))
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "alive"}) })
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		// 空仓库也要开放管理入口，让管理员启动同步或恢复；数据查询仍要求快照。
		if !s.cache.Health(ctx) {
			fail(w, 503, "NOT_READY")
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ready"})
	})
	m.HandleFunc("POST "+apiPrefix+"/login", s.login)
 m.HandleFunc("POST "+apiPrefix+"/embed/ticket",s.issueEmbed)
 m.HandleFunc("POST "+apiPrefix+"/embed/session",s.exchangeEmbed)
	m.HandleFunc("GET "+apiPrefix+"/me", s.auth(func(w http.ResponseWriter, r *http.Request) {
  role:="admin";if embeddedRequested(r){c,_:=s.verifyEmbed("session",r.Header.Get(embedSessionHeader),time.Now());role=embedRole(c)}
		writeJSON(w, 200, map[string]string{"role": role, "mode": s.opt.Mode})
	}))
	m.HandleFunc("POST "+apiPrefix+"/logout", s.auth(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "analytics_session", Path: "/", MaxAge: -1, HttpOnly: true, Secure: !s.opt.InsecureHTTP, SameSite: http.SameSiteStrictMode})
		writeJSON(w, 200, map[string]bool{"ok": true})
	}))
	m.HandleFunc("GET "+apiPrefix+"/status", s.auth(s.status))
 m.HandleFunc("GET "+apiPrefix+"/traffic/trend",s.auth(s.trafficTrend))
 m.HandleFunc("GET "+apiPrefix+"/admin/storage/gc",s.auth(s.snapshotGCStatus))
 m.HandleFunc("POST "+apiPrefix+"/admin/storage/gc",s.auth(s.snapshotGCAction))
 m.HandleFunc("GET "+apiPrefix+"/admin/resources/restart",s.auth(s.resourceRestartStatus))
	m.HandleFunc("GET "+apiPrefix+"/admin/sync/status", s.auth(func(w http.ResponseWriter,r *http.Request){
		writeJSON(w,http.StatusOK,s.syncer.Status())
	}))
 m.HandleFunc("GET "+apiPrefix+"/admin/cch-mirror/status",s.auth(s.cchMirrorStatus))
 m.HandleFunc("POST "+apiPrefix+"/query-jobs",s.auth(s.startQueryJob))
 m.HandleFunc("POST "+apiPrefix+"/log-exports",s.auth(s.startLogExport))
 m.HandleFunc("GET "+apiPrefix+"/log-exports",s.auth(s.listLogExports))
 m.HandleFunc("GET "+apiPrefix+"/log-exports/{id}",s.auth(s.getLogExport))
 m.HandleFunc("POST "+apiPrefix+"/log-exports/{id}/cancel",s.auth(s.cancelLogExport))
 m.HandleFunc("DELETE "+apiPrefix+"/log-exports/{id}",s.auth(s.deleteLogExport))
 m.HandleFunc("GET "+apiPrefix+"/log-exports/{id}/download",s.auth(s.downloadLogExport))
 m.HandleFunc("POST "+apiPrefix+"/bills/preflight",s.auth(s.billPreflight))
 m.HandleFunc("POST "+apiPrefix+"/bills/preview",s.auth(s.startBillPreview))
 m.HandleFunc("POST "+apiPrefix+"/bills",s.auth(s.createBill))
 m.HandleFunc("GET "+apiPrefix+"/bills",s.auth(s.listBills))
 m.HandleFunc("GET "+apiPrefix+"/bills/{id}",s.auth(s.getBill))
 m.HandleFunc("POST "+apiPrefix+"/bills/{id}/cancel",s.auth(s.cancelBill))
 m.HandleFunc("POST "+apiPrefix+"/bills/{id}/recover-publication",s.auth(s.recoverBillPublication))
 m.HandleFunc("POST "+apiPrefix+"/bills/{id}/void",s.auth(s.voidBill))
 m.HandleFunc("DELETE "+apiPrefix+"/bills/{id}",s.auth(s.deleteBill))
 m.HandleFunc("GET "+apiPrefix+"/bills/{id}/artifacts/{artifact}",s.auth(s.downloadBillArtifact))
 m.HandleFunc("GET "+apiPrefix+"/query-jobs",s.auth(s.listQueryJobs))
 m.HandleFunc("GET "+apiPrefix+"/query-jobs/{job}",s.auth(s.getQueryJob))
 m.HandleFunc("POST "+apiPrefix+"/query-jobs/{job}/cancel",s.auth(s.cancelQueryJob))
 m.HandleFunc("POST "+apiPrefix+"/query-jobs/{job}/release",s.auth(s.releaseQueryWaiter))
 m.HandleFunc("GET "+apiPrefix+"/preaggregates",s.auth(s.preaggregateStatus))
 m.HandleFunc("POST "+apiPrefix+"/admin/self-ranking/identity-check",s.auth(s.startSelfIdentityAudit))
 m.HandleFunc("GET "+apiPrefix+"/admin/data-consistency/checkpoint",s.auth(s.consistencyCheckpointStatus))
 m.HandleFunc("POST "+apiPrefix+"/admin/data-consistency/check",s.auth(s.startDataConsistencyAudit))
 m.HandleFunc("POST "+apiPrefix+"/admin/data-consistency/repair",s.auth(s.startDataConsistencyRepair))
 m.HandleFunc("POST "+apiPrefix+"/admin/preaggregates/rebuild",s.auth(s.startDerivedRebuild))
 m.HandleFunc("POST "+apiPrefix+"/admin/preaggregates/warm",s.auth(s.startManualWarm))
 m.HandleFunc("POST "+apiPrefix+"/admin/preaggregates/daily-warm",s.auth(s.startDailyWarm))
 m.HandleFunc("POST "+apiPrefix+"/admin/preaggregates/daily-warm/control",s.auth(s.controlDailyWarm))
	m.HandleFunc("GET "+apiPrefix+"/sync/runs", s.auth(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.syncer.Runs()) }))
	m.HandleFunc("GET "+apiPrefix+"/snapshots", s.auth(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.store.Snapshots()) }))
	m.HandleFunc("GET "+apiPrefix+"/backups", s.auth(s.backupList))
 m.HandleFunc("GET "+apiPrefix+"/backups/cloud",s.auth(s.cloudBackups))
 m.HandleFunc("POST "+apiPrefix+"/admin/backup/delete",s.auth(s.deleteBackup))
 m.HandleFunc("GET "+apiPrefix+"/backups/staged",s.auth(s.stagedRestores))
 m.HandleFunc("POST "+apiPrefix+"/admin/backup/restore/cloud",s.auth(s.startCloudRestore))
 m.HandleFunc("POST "+apiPrefix+"/admin/backup/restore/upload",s.auth(s.uploadRestore))
 m.HandleFunc("POST "+apiPrefix+"/admin/backup/restore/preflight",s.auth(s.startRestorePreflight))
 m.HandleFunc("POST "+apiPrefix+"/admin/backup/restore/prepare",s.auth(s.startPrepareRestore))
 m.HandleFunc("POST "+apiPrefix+"/admin/backup/restore/activate",s.auth(s.scheduleRestoreActivation))
	m.HandleFunc("POST "+apiPrefix+"/admin/backup", s.auth(s.backupCreate))
	m.HandleFunc("POST "+apiPrefix+"/admin/backup/verify", s.auth(s.backupVerify))
	m.HandleFunc("GET "+apiPrefix+"/admin/backup/task", s.auth(s.backupTaskStatus))
	m.HandleFunc("POST "+apiPrefix+"/admin/backup/task", s.auth(s.startBackupTask))
	m.HandleFunc("POST "+apiPrefix+"/admin/backup/task/{id}/cancel", s.auth(s.cancelBackupTask))
	m.HandleFunc("POST "+apiPrefix+"/admin/backup/task/{id}/retry", s.auth(s.startBackupTask))
	m.HandleFunc("POST "+apiPrefix+"/queries", s.auth(s.createQuery))
 m.HandleFunc("GET "+apiPrefix+"/filter-options",s.auth(s.filterSuggestions))
	m.HandleFunc("GET "+apiPrefix+"/queries/{id}/{operation}", s.auth(s.query))
	m.HandleFunc("POST "+apiPrefix+"/admin/sync", s.auth(s.syncAction))
	m.HandleFunc("PUT "+apiPrefix+"/admin/settings", s.auth(s.settings))
 m.HandleFunc("GET "+apiPrefix+"/admin/config",s.auth(s.runtimeConfigView))
 m.HandleFunc("GET "+apiPrefix+"/admin/config/k3s",s.auth(s.kubeConfigStatus))
 m.HandleFunc("POST "+apiPrefix+"/admin/config/k3s",s.auth(s.kubeConfigEdit))
 m.HandleFunc("POST "+apiPrefix+"/admin/config/k3s/restart",s.auth(s.kubeRestart))
 m.HandleFunc("GET "+apiPrefix+"/admin/pg-health",s.auth(s.pgHealth))
 m.HandleFunc("GET "+apiPrefix+"/admin/pg-maintenance",s.auth(s.pgMaintenanceStatus))
 m.HandleFunc("POST "+apiPrefix+"/admin/pg-maintenance/start",s.auth(s.startPGMaintenance))
 m.HandleFunc("POST "+apiPrefix+"/admin/pg-maintenance/cancel",s.auth(s.cancelPGMaintenance))
 m.HandleFunc("GET "+apiPrefix+"/admin/error-governance",s.auth(s.errorGovernanceStatus))
 m.HandleFunc("GET "+apiPrefix+"/admin/error-governance/audit",s.auth(s.errorCleanupAuditPage))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/clusters",s.auth(s.startErrorClusters))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/clusters/control",s.auth(s.controlErrorClusters))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/preview",s.auth(s.previewErrorCleanup))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/start",s.auth(s.startErrorCleanup))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/control",s.auth(s.controlErrorCleanup))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/rules",s.auth(s.saveErrorAutoRule))
 m.HandleFunc("GET "+apiPrefix+"/admin/error-governance/overview",s.auth(s.errorAttributionStatus))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/overview",s.auth(s.startErrorAttribution))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/overview/cancel",s.auth(s.cancelErrorAttribution))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/drilldown",s.auth(s.startErrorDrilldown))
 m.HandleFunc("GET "+apiPrefix+"/admin/error-governance/drilldown/{job}",s.auth(s.errorDrilldownJob))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/drilldown/{job}/release",s.auth(s.releaseErrorDrilldown))
 m.HandleFunc("GET "+apiPrefix+"/admin/error-governance/alerts",s.auth(s.errorAlertStatus))
 m.HandleFunc("POST "+apiPrefix+"/admin/error-governance/alerts/rules",s.auth(s.saveErrorAlertRule))
 m.HandleFunc("POST "+apiPrefix+"/error-alert-delivery/claim",s.auth(s.claimErrorAlert))
 m.HandleFunc("POST "+apiPrefix+"/error-alert-delivery/ack",s.auth(s.ackErrorAlert))
 m.HandleFunc("POST "+apiPrefix+"/admin/config/preview",s.auth(s.runtimeConfigPreview))
 m.HandleFunc("POST "+apiPrefix+"/admin/config/test",s.auth(s.runtimeConfigTest))
 m.HandleFunc("PUT "+apiPrefix+"/admin/config",s.auth(s.runtimeConfigSave))
	m.HandleFunc("PUT "+apiPrefix+"/admin/currency", s.auth(s.setCurrency))
	m.HandleFunc("POST "+apiPrefix+"/admin/verify", s.auth(s.verify))
	m.HandleFunc("POST "+apiPrefix+"/admin/rollback", s.auth(s.rollback))
	m.HandleFunc("POST "+apiPrefix+"/admin/bulk-import", s.auth(s.bulkImport))
	m.HandleFunc("POST "+apiPrefix+"/admin/bulk-import/start", s.auth(s.startBulkImport))
 m.HandleFunc("POST "+apiPrefix+"/admin/catchup/start",s.auth(s.startCatchup))
	m.HandleFunc("POST "+apiPrefix+"/admin/bulk-import/stop", s.auth(s.stopBulkImport))
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			fail(w, 404, "NOT_FOUND")
			return
		}
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			data, e := fs.ReadFile(assets, "index.html")
			if e != nil {
				http.Error(w, "Portal build missing", 503)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(data)
			return
		}
		http.FileServer(http.FS(assets)).ServeHTTP(w, r)
	})
}
func (s *Server) billPreflight(w http.ResponseWriter, r *http.Request) {
 var request struct {
  SnapshotID string `json:"snapshot_id"`
  StartDate string `json:"start_date"`
  EndDate string `json:"end_date"`
  UserID int64 `json:"user_id,omitempty"`
  TokenID int64 `json:"token_id,omitempty"`
  Group string `json:"group,omitempty"`
 }
 if decode(w,r,&request)!=nil { fail(w,400,"INVALID_BILL_PREFLIGHT"); return }
 snapshotID:=strings.TrimSpace(request.SnapshotID)
 m:=s.store.Current()
 if snapshotID!=""&&snapshotID!="latest" {
  var err error
  m,err=s.store.Version(snapshotID)
  if err != nil { fail(w,409,"SNAPSHOT_EXPIRED"); return }
 }
 scope:=AnalyticsBillScope{
  SnapshotID:m.ID,StartDate:request.StartDate,EndDate:request.EndDate,
  UserID:request.UserID,TokenID:request.TokenID,Group:strings.TrimSpace(request.Group),
  Currency:s.currency(),
 }
 if errors.Is(validateAnalyticsBillScope(scope),ErrAnalyticsBillSubjectRequired){
  writeAnalyticsBillError(w,ErrAnalyticsBillSubjectRequired,nil);return
 }
 release:=s.jobs.beginForeground()
 defer release()
 ctx,cancel:=context.WithTimeout(r.Context(),8*time.Second)
 defer cancel()
 result,err:=s.store.BillPreflight(ctx,m,scope,time.Now())
 if err!=nil {
  if errors.Is(err,ErrAnalyticsBillInvalid) { fail(w,400,"INVALID_BILL_PREFLIGHT"); return }
  if strings.Contains(strings.ToUpper(err.Error()),"SNAPSHOT") { fail(w,409,"SNAPSHOT_EXPIRED"); return }
  if errors.Is(err,context.DeadlineExceeded) { fail(w,503,"BILL_PREFLIGHT_TIMEOUT"); return }
  fail(w,503,"BILL_PREFLIGHT_FAILED"); return
 }
 writeJSON(w,200,result)
}

func (s *Server) cchMirrorStatus(w http.ResponseWriter, r *http.Request) {
	if s.cchMirror == nil { writeJSON(w, http.StatusOK, CCHMirrorStatus{Enabled:false, ObservedAt:time.Now().Unix()}); return }
	writeJSON(w, http.StatusOK, s.cchMirror.Status())
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	m := s.store.Current()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	resource := s.measureResource()
	lag := int64(-1)
	if m.DataAsOf > 0 {
		lag = time.Now().Unix() - m.DataAsOf
	}
	cchStatus := CCHMirrorStatus{Enabled:false, ObservedAt:time.Now().Unix()}
	if s.cchMirror != nil { cchStatus = s.cchMirror.Status() }
	writeJSON(w, 200, map[string]any{"mode": s.opt.Mode, "version": s.opt.Version, "cch_mirror": cchStatus, "environment":map[string]string{"id":s.opt.Source.LocalSite,"name":s.opt.EnvironmentName}, "snapshot": Info(m), "lag_seconds": lag, "sync": s.syncer.Status(), "settings": s.syncer.Config(), "history_days": s.syncer.HistoryDays, "redis_ok": s.cache.Health(ctx), "cache": s.cache.Metrics(), "duckdb": s.store.EngineStatus(m), "customer_api":s.customerLaneStatus(m), "customer_api_available":s.authenticated(r)&&(s.selfRanking!=nil||s.logCompat!=nil), "redis": s.cache.Diagnostics(ctx), "resource": resource, "warm_guard": s.warmGuard.view(), "storage": s.storageInfo(m), "engine_budget_limits": s.engineBudgetLimits(), "handoff_pending": handoffPending(m), "catchup_batch_size": catchupBatch(m.DataAsOf,time.Now().Unix()), "catchup_defaults":map[string]any{"batch_size":s.defaultCatchupBatch(),"io_bytes_per_second":s.defaultCatchupRate()}, "go_heap_bytes": mem.HeapAlloc, "go_sys_bytes": mem.Sys, "go_memory":goResourceSample(), "memory_recovery":s.store.memoryRecoveryStatus(), "io_limit_mode": "application-estimate; physical hard limit depends on host", "resource_target": "1 CPU / 1 GiB", "currency": s.currency(), "backup": map[string]any{"target": s.opt.Backup.Target, "last": s.store.LastBackup()}, "detail_text_enabled": s.opt.Source.IncludeText, "coverage_warning": "Mirror beta; source date stability, historical correction coverage and production parity not certified"})
}
func (s *Server) backupList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"target": s.opt.Backup.Target, "records": s.store.BackupRecords(), "target_id":backupDeleteTargetID(s.opt.Backup)})
}

func (s *Server) backupCreate(w http.ResponseWriter, r *http.Request) {
	if s.opt.Backup.Target == "none" {
		fail(w, 409, "BACKUP_NOT_CONFIGURED")
		return
	}
	var body backupRequest
	if decode(w, r, &body) != nil || !body.normalize(s.opt.Backup.Target) {
		fail(w, 400, "INVALID_BACKUP_REQUEST")
		return
	}
	if e := http.NewResponseController(w).SetWriteDeadline(time.Time{}); e != nil && !errors.Is(e, http.ErrNotSupported) {
		fail(w, 500, "BACKUP_DEADLINE_FAILED")
		return
	}
	if !s.backups.tryAcquire(backupOperationCreate) {
		fail(w, 409, "BACKUP_BUSY")
		return
	}
	defer s.backups.release()
	ctx, cancel := context.WithTimeout(r.Context(), backupTaskTimeout)
	defer cancel()
	cfg := s.opt.Backup
	cfg.reserveBytes = s.backupReserve
	var record BackupRecord
	var err error
	if body.Format == "objects" {
		record, err = s.store.BackupObjects(ctx, cfg, body.SnapshotID)
	} else {
		record, err = s.store.Backup(ctx, cfg, body.SnapshotID)
	}
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			fail(w, 499, "BACKUP_CANCELED")
			return
		}
		if errors.Is(err, errBackupDisk) {
			fail(w, 507, "BACKUP_DISK_BUDGET")
			return
		}
		if errors.Is(err, errBackupArchiveLimit) {
			fail(w, 413, "BACKUP_ARCHIVE_LIMIT")
			return
		}
		if strings.Contains(err.Error(), "SNAPSHOT_EXPIRED") {
			fail(w, 409, "SNAPSHOT_EXPIRED")
			return
		}
		log.Printf("analytics backup failed: %T", err)
		fail(w, 502, "BACKUP_FAILED")
		return
	}
	writeJSON(w, 200, record)
}

func (s *Server) backupVerify(w http.ResponseWriter, r *http.Request) {
 if !s.backups.tryAcquire(backupOperationVerify){fail(w,409,"BACKUP_BUSY");return}
 defer s.backups.release()
 if r.ContentLength>maxBackupArchiveSize{fail(w,413,"BACKUP_ARCHIVE_LIMIT");return}
 controller:=http.NewResponseController(w)
 if e:=controller.SetReadDeadline(time.Now().Add(30*time.Minute));e!=nil&&!errors.Is(e,http.ErrNotSupported){fail(w,500,"BACKUP_DEADLINE_FAILED");return}
 if e:=controller.SetWriteDeadline(time.Time{});e!=nil&&!errors.Is(e,http.ErrNotSupported){fail(w,500,"BACKUP_DEADLINE_FAILED");return}
 ctx,cancel:=context.WithTimeout(r.Context(),30*time.Minute);defer cancel()
 // No upload staging at all; compressed and decompressed streams have
 // independent bounds, including chunked requests with unknown length.
 r.Body=http.MaxBytesReader(w,r.Body,maxBackupArchiveSize+1)
 manifest,e:=VerifyBackupStream(ctx,r.Body)
 if e!=nil{
  if errors.Is(e,errBackupArchiveLimit){fail(w,413,"BACKUP_ARCHIVE_LIMIT");return}
  if ctx.Err()!=nil{fail(w,499,"BACKUP_CANCELED");return}
  fail(w,422,"BACKUP_VERIFY_FAILED");return
 }
 writeJSON(w,200,struct{
  BackupManifest
  VerificationScope string `json:"verification_scope"`
  RestoreReady bool `json:"restore_ready"`
 }{manifest,"archive-and-original-snapshot-manifest",false})
}

func (s *Server) createQuery(w http.ResponseWriter, r *http.Request) {
	var req QueryRequest
	if decode(w, r, &req) != nil {
		fail(w, 400, "INVALID_QUERY")
		return
	}
	m, e := s.store.Version(req.SnapshotID)
	if e != nil {
		fail(w, 409, "SNAPSHOT_EXPIRED")
		return
	}
	q, e := Resolve(m, req)
	if e != nil {
		fail(w, 400, e.Error())
		return
	}
	if q.Start >= m.DataAsOf || q.End <= m.CoverageStart {
		fail(w, 409, "WINDOW_NOT_COVERED")
		return
	}
	requested := q
	partial := q.Start < m.CoverageStart || q.End > m.DataAsOf
	if q.Start < m.CoverageStart {
		q.Start = m.CoverageStart
	}
	if q.End > m.DataAsOf {
		q.End = m.DataAsOf
	}
	var token [16]byte
	if _, e = rand.Read(token[:]); e != nil {
		fail(w, 500, "QUERY_ID_FAILED")
		return
	}
	id := hex.EncodeToString(token[:])
	s.queriesMu.Lock()
	for key, v := range s.queries {
		if v.Expires.Before(time.Now()) {
			delete(s.queries, key)
		}
	}
	if len(s.queries) >= 512 {
		s.queriesMu.Unlock()
		fail(w, 429, "TOO_MANY_QUERY_CONTEXTS")
		return
	}
	s.queries[id] = storedQuery{q, time.Now().Add(10 * time.Minute)}
	s.queriesMu.Unlock()
	writeJSON(w, 200, map[string]any{"query_id": id, "query": q, "snapshot": Info(m), "partial": partial, "requested_window": requested})
}
func (s *Server) lookup(id string) (Query, Manifest, error) {
	s.queriesMu.Lock()
	item, ok := s.queries[id]
	s.queriesMu.Unlock()
	if !ok || time.Now().After(item.Expires) {
		return Query{}, Manifest{}, errors.New("QUERY_EXPIRED")
	}
	m, e := s.store.Version(item.Q.SnapshotID)
	return item.Q, m, e
}
func paramInt(r *http.Request, k string, def, min, max int) (int, error) {
	v := r.URL.Query().Get(k)
	if v == "" {
		return def, nil
	}
	n, e := strconv.Atoi(v)
	if e != nil || n < min || n > max {
		return 0, errors.New("invalid " + k)
	}
	return n, nil
}
func (s *Server) query(w http.ResponseWriter, r *http.Request) {
	q, m, e := s.lookup(r.PathValue("id"))
	if e != nil {
		fail(w, 409, e.Error())
		return
	}
	operation := r.PathValue("operation")
	timeout := 30*time.Second
	if operation=="export" {
		timeout=5*time.Minute
		// The normal server write deadline is 90 seconds; large log exports need a scoped extension.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(6*time.Minute))
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	values := r.URL.Query()
	limit, e := paramInt(r, "limit", 50, 1, 200)
	if e != nil {
		fail(w, 400, "INVALID_LIMIT")
		return
	}
	offset, e := paramInt(r, "offset", 0, 0, 100000)
	if e != nil {
		fail(w, 400, "INVALID_OFFSET")
		return
	}
	// Hold the foreground reservation for direct reads until the handler
	// returns. Legacy cached operations reserve only on a cache miss below.
	switch operation {
	case "logs", "detail", "error-detail", "error-ips", "error-logs", "export", "ranking-export":
		defer s.jobs.beginForeground()()
	}
	var data any
	switch operation {
	case "logs":
  include:=values.Get("include_total")
  if include!=""&&include!="0"&&include!="1"{fail(w,400,"INVALID_INCLUDE_TOTAL");return}
  if include=="0"{data,e=s.store.ListWithoutTotal(ctx,m,q,limit,values.Get("cursor"))}else{data,e=s.store.List(ctx,m,q,limit,values.Get("cursor"))}
	case "detail", "error-detail":
		id, _ := strconv.ParseInt(values.Get("id"), 10, 64)
		src, _ := strconv.ParseInt(values.Get("source_id"), 10, 64)
		var row Record
		var err error
		if operation == "error-detail" {
			row, err = s.store.ErrorDetail(ctx,m,q,values.Get("code"),values.Get("ip"),id,values.Get("site"),src)
		} else {
			row, err = s.store.Detail(ctx,m,q,id,values.Get("site"),src)
		}
		e = err
		if e == nil {
			row["category"] = q.Category
			if q.Category == "common" {
				row["billing"] = explainBilling(row, s.currency())
			}
			// Governance fingerprints are internal, not opt-in log content.
			if d:=detailFields(row);d[errorLabelKey]!=nil||d[errorCleanableKey]!=nil{delete(d,errorLabelKey);delete(d,errorCleanableKey);if raw,err:=json.Marshal(d);err==nil{row["detail"]=string(raw)}}
			data = row
		}
	case "statistics", "rankings", "ranking":
  req:=queryJobRequest{Operation:operation,Dimension:values.Get("dimension"),Limit:limit,Offset:offset}
  for _,x:=range []struct{key string;dst *rankTokenID}{{"token_id",&req.TokenID},{"channel_id",&req.ChannelID}}{if v:=values.Get(x.key);v!=""{n,e:=strconv.ParseInt(v,10,64);if e!=nil{fail(w,400,"INVALID_QUERY_JOB");return};*x.dst=rankTokenID(n)}}
  if values.Has("group_name"){v:=values.Get("group_name");req.GroupName=&v};if values.Has("channel_name"){v:=values.Get("channel_name");req.ChannelName=&v}
  if req.validate()!=nil{fail(w,400,"INVALID_QUERY_JOB");return}
  shape:=req.shape()
  b,ok,err:=s.cachedAdminResult(ctx,m,q,shape)
  if !ok{
   defer s.jobs.beginForeground()()
   b,err=s.computeAdminResult(ctx,m,q,shape,s.cache.Get,func(job context.Context)(any,error){
    defer s.jobs.beginForeground()()
    if e:=s.waitAdminMaintenance(job);e!=nil{return nil,e}
    switch operation{
    case "statistics":return s.statisticsHistoryCached(job,m,q)
    case "rankings":return s.store.RankingBundle(job,m,q,limit)
    default:
     return s.store.RankingPageScoped(job,m,q,req.Dimension,limit,offset,req.scope())
    }
   })
  }
		e = err
		if e == nil {
			data = json.RawMessage(b)
		}
	case "error-ips":
		data, e = s.store.ErrorIPs(ctx, m, q, values.Get("code"))
	case "error-logs":
		data, e = s.store.ErrorLogs(ctx, m, q, values.Get("code"), values.Get("ip"))
	case "export", "ranking-export":
		if e = checkFree(s.store.Root); e != nil {
			fail(w, 507, "DISK_LOW")
			return
		}
		dir := filepath.Join(s.store.Root, "exports")
		if e = os.MkdirAll(dir, 0700); e != nil {
			fail(w, 500, "EXPORT_FAILED")
			return
		}
		f, err := os.CreateTemp(dir, "export-*")
		if err != nil {
			fail(w, 500, "EXPORT_FAILED")
			return
		}
		defer os.Remove(f.Name())
		defer f.Close()
		archive := false
		if operation == "ranking-export" {
			writer := &boundedWriter{W: f, Remaining: 64 * 1024 * 1024}
			e = s.store.ExportRank(ctx, m, q, values.Get("dimension"), writer, s.currency())
		} else {
			archive,e = s.store.ExportPartitioned(ctx, m, q, f, s.currency(),dir)
		}
		if e != nil {
			log.Printf("analytics export %s snapshot=%s failed: %s (%T)", operation,m.ID,queryError(e),e)
			fail(w, 422, "EXPORT_BUDGET_OR_QUERY_FAILED")
			return
		}
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			fail(w, 500, "EXPORT_FAILED")
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		if operation == "ranking-export" {
			w.Header().Set("Content-Disposition", "attachment; filename=analytics-ranking.csv")
		} else if archive {
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", "attachment; filename=analytics-logs.zip")
		} else {
			w.Header().Set("Content-Disposition", "attachment; filename=analytics-logs.csv")
		}
		if info,err:=f.Stat();err==nil{w.Header().Set("Content-Length",strconv.FormatInt(info.Size(),10))}
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.Copy(w, f)
		return
	default:
		fail(w, 404, "UNKNOWN_OPERATION")
		return
	}
	if e != nil {
		reason:=queryError(e)
  log.Printf("analytics query %s snapshot=%s failed: %s (%T)", operation,m.ID,reason,e)
  writeJSON(w,503,map[string]any{"error":"QUERY_FAILED_OR_BUDGET_EXCEEDED","reason":reason})
		return
	}
	writeJSON(w, 200, map[string]any{"snapshot_id": m.ID, "query": q, "data": data})
}

type boundedWriter struct {
	W         io.Writer
	Remaining int64
}

func (w *boundedWriter) Write(b []byte) (int, error) {
	if int64(len(b)) > w.Remaining {
		return 0, errors.New("export byte limit")
	}
	n, e := w.W.Write(b)
	w.Remaining -= int64(n)
	return n, e
}
func (s *Server) syncAction(w http.ResponseWriter, r *http.Request) {
	if s.opt.Mode != "mirror" {
		fail(w, 409, "DEMO_HAS_NO_PG_SYNC")
		return
	}
	var body struct {
		Action string `json:"action"`
	}
	if decode(w, r, &body) != nil {
		fail(w, 400, "INVALID_ACTION")
		return
	}
	switch body.Action {
	case "trigger":
		s.syncer.Trigger()
	case "pause":
  if e:=s.syncer.requestPause();e!=nil{
   if errors.Is(e,errSyncIntentWrite){fail(w,500,e.Error())}else{fail(w,409,e.Error())};return
  }
		s.jobs.stopWarm()
	case "resume":
  if s.syncer.Status().PGMaintenanceHold{fail(w,409,"PG_MAINTENANCE_ACTIVE");return}
  if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
		if e:=s.syncer.requestResume();e!=nil{
   if errors.Is(e,errSyncIntentWrite){fail(w,500,e.Error())}else{fail(w,409,"BULK_IMPORT_ACTIVE")};return
  }
		s.syncer.Trigger()
	default:
		fail(w, 400, "INVALID_ACTION")
		return
	}
	writeJSON(w, 200, s.syncer.Status())
}
type bulkImportRequest struct {
	FromDate string `json:"from_date"`
	ToDate string `json:"to_date"`
	BatchSize *int `json:"batch_size"`
 SourceTimeoutSeconds *int `json:"source_timeout_seconds,omitempty"`
 SourceBatchMB *int `json:"source_batch_mb,omitempty"`
	Resources *EngineBudget `json:"resources,omitempty"`
	ResumeID string `json:"resume_id,omitempty"`
}

// Both the existing synchronous endpoint and the Portal job start use the
// exact same validation and administrator authentication.
func (s *Server) parseBulkRequest(w http.ResponseWriter, r *http.Request) (body bulkImportRequest, fromUnix, toUnix int64, batchSize int, ok bool) {
	if s.opt.Mode != "mirror" {
		fail(w, 409, "DEMO_HAS_NO_PG_SYNC")
		return
	}
	if decode(w, r, &body) != nil {
		fail(w, 400, "INVALID_BULK_IMPORT")
		return
	}
	from, fromErr := time.ParseInLocation("2006-01-02", body.FromDate, tz)
	to, toErr := time.ParseInLocation("2006-01-02", body.ToDate, tz)
	if fromErr != nil || toErr != nil || from.Format("2006-01-02") != body.FromDate ||
		to.Format("2006-01-02") != body.ToDate || !validBulkRange(from.Unix(), to.Unix()) {
		fail(w, 400, "INVALID_BULK_DATE_RANGE")
		return
	}
	batchSize = defaultBulkBatchSize
	if body.BatchSize != nil { batchSize = *body.BatchSize }
	if batchSize < 1 || batchSize > MaxBatchRows {
		fail(w, 400, "INVALID_BULK_BATCH_SIZE")
		return
	}
 if body.SourceTimeoutSeconds!=nil&&!validBulkSourceTimeout(*body.SourceTimeoutSeconds){fail(w,400,"INVALID_SOURCE_TIMEOUT");return}
 if body.SourceBatchMB!=nil&&!validSourceBatchMB(*body.SourceBatchMB){fail(w,400,"INVALID_SOURCE_BATCH_MB");return}
	return body, from.Unix(), to.Unix(), batchSize, true
}

// bulkImport retains the original synchronous curl contract.
func (s *Server) bulkImport(w http.ResponseWriter, r *http.Request) {
 if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
	body, from, to, batchSize, ok := s.parseBulkRequest(w,r)
	if !ok { return }
	// The legacy synchronous API retains its default maintenance budget.
	if body.Resources!=nil||body.ResumeID!=""||body.SourceBatchMB!=nil{fail(w,400,"USE_BULK_START_FOR_OPTIONS");return}
	if e := http.NewResponseController(w).SetWriteDeadline(time.Time{}); e != nil && !errors.Is(e, http.ErrNotSupported) {
		fail(w, 500, "BULK_IMPORT_DEADLINE_FAILED")
		return
	}
	opt:=bulkRunOptions{onReserved:s.jobs.stopWarm};if body.SourceTimeoutSeconds!=nil{opt.SourceTimeoutSeconds=*body.SourceTimeoutSeconds}
 n, e := s.syncer.BulkImport(r.Context(), from, to, batchSize, opt)
	if errors.Is(e, errBulkBusy) {
		fail(w, 409, "SYNC_BUSY")
		return
	}
	if e != nil {
		log.Printf("analytics bulk import failed: %T", e)
		writeJSON(w, 500, map[string]any{"error": "BULK_IMPORT_FAILED", "rows": n, "from": body.FromDate, "to": body.ToDate})
		return
	}
	s.queueWarm(s.store.Current())
	writeJSON(w, 200, map[string]any{"rows": n, "from": body.FromDate, "to": body.ToDate})
}

func (s *Server) startBulkImport(w http.ResponseWriter, r *http.Request) {
 if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
	body, from, to, batchSize, ok := s.parseBulkRequest(w,r)
	if !ok { return }
	// Rejected requests must not affect a running warm. The syncer invokes
	// onReserved after it owns the writer and before starting the worker.
 opt:=bulkRunOptions{Budget:body.Resources,ResumeID:body.ResumeID,onReserved:s.jobs.stopWarm};if body.SourceTimeoutSeconds!=nil{opt.SourceTimeoutSeconds=*body.SourceTimeoutSeconds};if body.SourceBatchMB!=nil{opt.SourceBatchMB=*body.SourceBatchMB}
 job, e := s.syncer.StartBulkImport(s.jobContext, from, to, batchSize, s.queueWarm,opt)
	switch {
	case errors.Is(e,errBulkBusy):
		fail(w,409,"SYNC_BUSY")
	case errors.Is(e,errBulkPause):
		fail(w,409,"PAUSE_SYNC_AND_WAIT_FIRST")
	case errors.Is(e,errBulkCheckpoint):
		fail(w,409,"BULK_CHECKPOINT_CHANGED")
	case errors.Is(e,errBulkSourceBatchBudget):
  fail(w,400,"UNSAFE_SOURCE_BATCH_MB")
 case errors.Is(e,errEngineBudget):
		fail(w,400,"UNSAFE_ENGINE_BUDGET")
	case errors.Is(e,errSpillSpace):
		fail(w,507,"SPILL_DISK_LOW")
	case e != nil:
		fail(w,503,"BULK_IMPORT_START_FAILED")
	default:
		writeJSON(w,202,job)
	}
}

func (s *Server) stopBulkImport(w http.ResponseWriter, r *http.Request) {
	if s.opt.Mode != "mirror" {
		fail(w,409,"DEMO_HAS_NO_PG_SYNC")
		return
	}
	var body struct { ID string `json:"id"` }
	if decode(w,r,&body) != nil || body.ID == "" {
		fail(w,400,"INVALID_BULK_JOB")
		return
	}
	job,e := s.syncer.StopBulkImport(body.ID)
	if e != nil {
		fail(w,409,"BULK_JOB_NOT_ACTIVE")
		return
	}
	writeJSON(w,202,job)
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	var cfg config.Config
	if decode(w, r, &cfg) != nil || cfg.Validate() != nil {
		fail(w, 400, "INVALID_SETTINGS")
		return
	}
	cfg=cfg.WithDefaults()
 if s.opt.Runtime!=nil{s.saveLegacySettings(w,r,cfg);return}
	if e:=s.syncer.SaveConfig(cfg);e!=nil{
		switch{case errors.Is(e,errBulkBusy):fail(w,409,"SYNC_BUSY");case errors.Is(e,errEngineBudget):fail(w,400,"UNSAFE_ENGINE_BUDGET");default:fail(w,500,"SETTINGS_PERSIST_FAILED")}
		return
	}
	writeJSON(w,200,cfg)
}
func (s *Server) verify(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	v, e := s.store.Verify(ctx)
	if e != nil {
		fail(w, 503, "SNAPSHOT_VERIFICATION_FAILED")
		return
	}
	writeJSON(w, 200, v)
}
func (s *Server) rollback(w http.ResponseWriter, r *http.Request) {
 if s.activationBlocked(){fail(w,409,"RESTORE_RESTART_REQUIRED");return}
	var body struct {
		Target   string `json:"target"`
		Expected string `json:"expected"`
	}
	if decode(w, r, &body) != nil || body.Target == "" || body.Expected == "" {
		fail(w, 400, "INVALID_ROLLBACK")
		return
	}
	// Reserve the same writer-job flag used by Once and BulkImport. A check
	// without reservation could let a rollback interleave with bulk pages.
	s.syncer.mu.Lock()
	if !s.syncer.status.Paused || s.syncer.status.Running || s.syncer.status.PGMaintenanceHold {
		s.syncer.mu.Unlock()
		fail(w, 409, "PAUSE_SYNC_AND_WAIT_FIRST")
		return
	}
	s.syncer.status.Running = true
	s.syncer.mu.Unlock()
	defer func() {
		s.syncer.mu.Lock()
		s.syncer.status.Running = false
		s.syncer.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	m, e := s.store.Rollback(ctx, body.Target, body.Expected)
	if e != nil {
		fail(w, 409, "ROLLBACK_FAILED")
		return
	}
	writeJSON(w, 200, Info(m))
}
func (s *Server) queueWarm(m Manifest) {
	if m.ID == "" {
		return
	}
	select {
	case s.warm <- m:
	default:
	}
}
func (s *Server) runWarm(ctx context.Context) {
 // At most one automatic target per wake. Hot windows get three turns,
 // then a complete historical day gets a turn when resources are healthy.
 ticker:=time.NewTicker(5*time.Second);defer ticker.Stop()
 daily,rolling,rollingTurns:=0,0,0
 var nextAuto time.Time
 for {
  select{case <-ctx.Done():return;case <-s.warm:case <-ticker.C:}
  if s.kubeRestarting.Load(){continue}
  func(){
   release:=s.store.beginGCScope("");defer release()
   m:=s.store.Current()
   if s.runDailyWarmStep(ctx,m){return}
   policy:=s.cache.Policy()
   if !policy.AutoWarm||time.Now().Before(nextAuto){return}
   nextAuto=time.Now().Add(20*time.Second)
   lag:=s.autoCatchupLag(m)
   if lag>=6*3600{return}
   historyAllowed:=lag<3600&&s.warmGuard.historicalAllowed()
   if rollingTurns>=3&&historyAllowed&&s.warmOne(ctx,m,warmTargetsLimit(m,true,policy.WarmDays),&daily){rollingTurns=0;return}
   if s.warmOne(ctx,m,warmTargetsLimit(m,false,policy.WarmDays),&rolling){rollingTurns=min(3,rollingTurns+1);return}
   if historyAllowed&&s.warmOne(ctx,m,warmTargetsLimit(m,true,policy.WarmDays),&daily){rollingTurns=0}
  }()
 }
}
func Serve(cfg config.Config,assets fs.FS)error{return serveRuntime(cfg,assets,nil,"dev")}
func ServeManaged(assets fs.FS,version string)error{
 rc,unlock,e:=openRuntimeConfig();if e!=nil{return e};defer unlock()
 return serveRuntime(config.Config{},assets,rc,version)
}
func serveRuntime(cfg config.Config,assets fs.FS,rc *runtimeConfig,version string)error{
 get:=os.Getenv
 if rc!=nil{get=valueGetter(rc.active)}
 o,e:=readOptionsFrom(get)
	if e != nil {
		return e
	}
 root,control,unlock,e:=openManagedDataRoot(o.Root,o.RestoreControlDir,o.Source,o.RestoreAutoControl)
 if e!=nil{return e}
 defer unlock()
 o.Root=root;o.RestoreControlDir=control
 // Only after the exclusive data-root lock is acquired; this directory
 // contains query-generated disposable files, never manifest state.
 if e=cleanupRankScratch(root);e!=nil{return e}
 if e=cleanupExportScratch(root);e!=nil{return e}
 if e = checkBootstrapFiles(root); e != nil { return e }
	modePath := filepath.Join(root, "MODE")
	if b, e := os.ReadFile(modePath); e == nil {
		if strings.TrimSpace(string(b)) != o.Mode {
			return errors.New("demo and mirror must use separate data directories")
		}
	} else if errors.Is(e, os.ErrNotExist) {
		if e = os.WriteFile(modePath, []byte(o.Mode+"\n"), 0600); e != nil {
			return e
		}
	} else {
		return e
	}
	if o.Mode == "mirror" {
		identity, e := o.Source.Identity()
		if e != nil {
			return e
		}
		path := filepath.Join(root, "SOURCE_IDENTITY")
		if b, e := os.ReadFile(path); e == nil {
			if strings.TrimSpace(string(b)) != identity {
				return errors.New("source identity changed; use a separate data directory")
			}
		} else if errors.Is(e, os.ErrNotExist) {
			if _, statErr := os.Stat(filepath.Join(root, "CURRENT")); statErr == nil {
				return errors.New("existing snapshot has no bound source identity; preserve it and rebuild into a new data directory")
			}
			if e = os.WriteFile(path, []byte(identity+"\n"), 0600); e != nil {
				return e
			}
		} else {
			return e
		}
  if e=persistSourceSite(root,o.Source.LocalSite);e!=nil{return e}
	}
 if rc!=nil{
  if e=rc.migrateLegacy(root);e!=nil{return e}
  get=valueGetter(rc.active)
  o,e=readOptionsFrom(get);if e!=nil{return e}
  o.Root=root;o.RestoreControlDir=control;o.Runtime=rc
  _,cfg,e=validateRuntimeValues(rc.active);if e!=nil{return e}
 }else{
	settingsPath := filepath.Join(root, "settings.json")
	if b, e := os.ReadFile(settingsPath); e == nil {
		if e = json.Unmarshal(b, &cfg); e != nil || cfg.Validate() != nil {
			return errors.New("invalid persisted settings")
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return e
	}
 }
	cfg=cfg.WithDefaults()
	if e=validateOrdinaryBudget(configBudget(cfg),resourceSample());e!=nil{return e}
 ConfigureProcessResources()
 if o.Mode=="mirror"{configureResourceStrategy(o.ResourceStrategy)}
	start := todayStart(time.Now()) - int64(o.InitialDays-1)*86400
	store, e := NewStore(root, cfg.DuckDBMemoryMB, start)
	if e != nil { return e }
	if e = validateBootstrapStartup(root,store.Current()); e != nil { return e }
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cache, e := NewResultCache(ctx, o.RedisURL, o.RedisNamespace)
	if e != nil {
		return e
	}
	defer cache.Close()
	syncer := NewSyncer(store, o.Source, cfg, o.HistoryDays)
 if o.Mode=="mirror"{
  identity,e:=o.Source.Identity();if e!=nil{return e}
  activation,e:=syncActivationGeneration(control);if e!=nil{return e}
  syncer.initializeSyncIntent(identity,activation,get("ANALYTICS_START_PAUSED")=="0")
 }
	if o.Mode == "demo" {
		if _, e = SeedDemo(ctx, store); e != nil {
			return e
		}
		syncer.Pause(true)
	}
 // Set last: the runtime configuration path above re-reads o.
 o.Version=version
	s, e := NewServer(o, store, syncer, cache, assets)
	if e != nil {
		return e
	}
	if o.CCHMirrorEnabled {
		cchMirror, e := NewCCHMirror(root, o.CCHSource, o.CCHMirrorBatch, o.CCHMirrorInterval)
		if e != nil { return e }
		s.cchMirror = cchMirror
		go cchMirror.Run(ctx)
	}
	s.jobContext = ctx
 s.warmGuard=newWarmResourceGuard(root,time.Now())
 if o.Mode=="mirror"{
  configureResourceStores(store,s.selfStore,newMemoryRecovery(root,o.ResourceStrategy))
  s.warmGuard.strategy=o.ResourceStrategy
 }
 s.warmControl.load(root)
	server := &http.Server{Addr: o.Listen, Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 45 * time.Second, MaxHeaderBytes: 32 * 1024}
 // Bind before starting any background worker. The guard additionally
 // delays cache warming during startup; /healthz never acquires its lock.
 listener,e:=net.Listen("tcp",o.Listen);if e!=nil{return e}
 // Resume only after the data root, resource stores and listener are ready.
 // Both workers pin their snapshots before GC or HTTP can run.
 defer func(){stop();shutdown,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel();if e:=s.billService.Close(shutdown);e!=nil{log.Printf("analytics bill export shutdown: %v",e)}}()
 if e=s.billService.ResumeInterrupted(ctx,!s.activationBlocked());e!=nil{listener.Close();return e}
 if e=s.logExports.ResumeInterrupted(ctx,!s.activationBlocked());e!=nil{listener.Close();return e}
	errc := make(chan error, 1)
	go func() { errc <- server.Serve(listener) }()
 go s.runWarmGuard(ctx)
 autoCleanupDone:=make(chan struct{})
 go func(){defer close(autoCleanupDone);s.runErrorAutoScheduler(ctx)}()
 defer func(){stop();<-autoCleanupDone}()
 errorAlertsDone:=make(chan struct{})
 go func(){defer close(errorAlertsDone);s.runErrorAlertScheduler(ctx)}()
 defer func(){stop();<-errorAlertsDone;shutdown,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel();_ = s.waitErrorAttribution(shutdown)}()
 logPruneDone:=make(chan struct{})
 go func(){defer close(logPruneDone);s.logExports.runPrune(ctx)}()
 defer func(){stop();<-logPruneDone;shutdown,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel();if e:=s.logExports.Close(shutdown);e!=nil{log.Printf("analytics log export shutdown: %v",e)}}()
	go s.runWarm(ctx)
 gcDone:=make(chan struct{})
 go func(){defer close(gcDone);s.runSnapshotGC(ctx)}()
 // The GC worker must exit before the process releases its data-root lock.
 defer func(){stop();<-gcDone}()
	if o.Mode == "mirror" {
		go syncer.Run(ctx, s.queueWarm)
	}
 s.queueWarm(store.Current())
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		e := server.Shutdown(shutdown)
		if waitErr := syncer.WaitBulk(shutdown); e == nil { e = waitErr }
		if waitErr := s.billService.Close(shutdown); e == nil { e = waitErr }
  if waitErr:=s.logExports.Close(shutdown);e==nil{e=waitErr}
  if waitErr:=s.waitPGMaintenance(shutdown);e==nil{e=waitErr}
  <-autoCleanupDone
  <-errorAlertsDone
  if waitErr:=s.waitErrorAttribution(shutdown);e==nil{e=waitErr}
  if waitErr:=s.waitErrorCleanup(shutdown);e==nil{e=waitErr}
		if waitErr := s.backups.wait(shutdown); e == nil { e = waitErr }
		return e
	case e := <-errc:
		if errors.Is(e, http.ErrServerClosed) {
			return nil
		}
		return e
	}
}

func (s *Server) measureResource() map[string]any {
	s.resourceMu.Lock()
	defer s.resourceMu.Unlock()
	now := resourceSample()
	old := s.lastResource
	s.lastResource = now
	rates := map[string]any{}
	seconds := float64(now.Time-old.Time) / 1e9
	if old.Time > 0 && seconds > 0 {
		for k, v := range now.Devices {
			p, ok := old.Devices[k]
			if !ok {
				continue
			}
			r, w, ri, wi := v.ReadBytes-p.ReadBytes, v.WriteBytes-p.WriteBytes, v.ReadOps-p.ReadOps, v.WriteOps-p.WriteOps
			if r < 0 || w < 0 || ri < 0 || wi < 0 {
				continue
			}
			rates[k] = map[string]float64{"read_bytes_per_sec": float64(r) / seconds, "write_bytes_per_sec": float64(w) / seconds, "combined_iops": float64(ri+wi) / seconds}
		}
	}
	return map[string]any{"sample": now, "rates": rates, "boundary": "cgroup device rates cover the entire analytics container; not sync-only. No device mapping or hard-limit proof."}
}
