package server

import (
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/config"
	"github.com/QuantumNous/new-api/ops-site/internal/cron/probe"
	adminhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/admin"
	alertrulehandler "github.com/QuantumNous/new-api/ops-site/internal/handler/alert_rule"
	audithandler "github.com/QuantumNous/new-api/ops-site/internal/handler/audit"
	portalhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/portal"
	balancehandler "github.com/QuantumNous/new-api/ops-site/internal/handler/balance"
	channelhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/channel"
	channeldetailhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/channel_detail"
	cronhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/cron"
	degradationrulehandler "github.com/QuantumNous/new-api/ops-site/internal/handler/degradation_rule"
	errorhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/errors"
	modeltesthandler "github.com/QuantumNous/new-api/ops-site/internal/handler/modeltest"
	tokenhandler "github.com/QuantumNous/new-api/ops-site/internal/handler/token"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/mainstation/channelcache"
	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
	"github.com/QuantumNous/new-api/ops-site/internal/server/middleware"
	errorservice "github.com/QuantumNous/new-api/ops-site/internal/service/errors"
	modeltestsvc "github.com/QuantumNous/new-api/ops-site/internal/service/modeltest"
	tokenservice "github.com/QuantumNous/new-api/ops-site/internal/service/token"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/adminclient"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/modeltestclient"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/sqlexecclient"
)

// NewRouter 创建并配置 Gin 路由
func NewRouter(cfg *config.Config, db *gorm.DB, secretMgr secret.Manager, sqlexecClient *sqlexecclient.Client, probeRepo *opsdb.ProbeRepo, prober *probe.DefaultProber, probeHistoryRepo *opsdb.ProbeHistoryRepo, adminClient *adminclient.Client, channelCache *channelcache.ChannelCache, stationPoller balancehandler.StationPoller) *gin.Engine {
	// 根据配置设置 Gin 模式
	if cfg.Mode == "release" {
		gin.SetMode(gin.ReleaseMode)
	}

	router := gin.New()

	// 中间件顺序：Recovery → RequestID → CORS
	router.Use(gin.Recovery())
	router.Use(RequestIDMiddleware())
	router.Use(CORSMiddleware(cfg))

	// 健康检查端点
	router.GET("/health", func(c *gin.Context) {
		c.JSON(200, gin.H{
			"success": true,
			"data": gin.H{
				"version": "dev",
				"mode":    cfg.Mode,
			},
		})
	})

	// dev-only：登录页默认值预填。仅 dev 模式回传 .env 里的 bootstrap 凭据，
	// 省去本地反复手输。非 dev 一律返回空对象，admin 令牌绝不出后端。
	// 注册在 apiV1 鉴权组之前，故为 public（登录页此时尚无凭据）。
	router.GET("/api/v1/dev/login-defaults", loginDefaultsHandler(cfg))

	// 静态资源：直接挂根路径，让 embed FS 按原始路径提供
	sub, err := fs.Sub(WebDist, "web_dist")
	if err == nil {
		fileServer := http.FileServer(http.FS(sub))
		// basePath="/ops" 的剥离由最外层 server.StripBasePath 统一处理，
		// 浏览器请求 /ops/static/js/xxx → StripBasePath 剥成 /static/js/xxx → 这里匹配
		router.GET("/static/*filepath", func(c *gin.Context) {
			fileServer.ServeHTTP(c.Writer, c.Request)
		})
	}

	// SPA fallback：未匹配路径返回 index.html。
	// 但 /api/* 不应吃 HTML 兜底，否则前端 / e2e 探针会把"路由未注册"误读为 200 成功。
	router.NoRoute(func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			c.JSON(http.StatusNotFound, gin.H{
				"success": false,
				"code":    "route_not_found",
				"message": "no route: " + c.Request.Method + " " + c.Request.URL.Path,
			})
			return
		}
		data, err := WebDist.ReadFile("web_dist/index.html")
		if err != nil {
			c.String(http.StatusNotFound, "index.html not found")
			return
		}
		c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	})

	// API 路由组 — 接入 MainStationAuth 中间件（Story 0.8）
	apiV1 := router.Group("/api/v1")
	apiV1.Use(middleware.MainStationAuth(cfg))

	portalH := portalhandler.New(db, urlValidatorMode(cfg))
	apiV1.GET("/portal-links", portalH.List)
	apiV1.POST("/portal-links", portalH.Create)
	apiV1.PUT("/portal-links/:id", portalH.Update)
	apiV1.DELETE("/portal-links/:id", portalH.Delete)

	// 已有 API（移到 apiV1 下）
	cronH := cronhandler.New(db)
	apiV1.GET("/cron-runs", cronH.GetRuns)
	apiV1.GET("/cron-jobs", cronH.GetJobs)

	auditH := audithandler.New(db)
	apiV1.GET("/audit-logs", auditH.List)

	alertRuleH := alertrulehandler.New(db)
	apiV1.GET("/alert-rules", alertRuleH.List)
	apiV1.POST("/alert-rules", alertRuleH.Create)
	apiV1.PUT("/alert-rules/:id", alertRuleH.Update)
	apiV1.DELETE("/alert-rules/:id", alertRuleH.Delete)

	// 降级规则 API（Story 1.2）
	degradationRuleH := degradationrulehandler.New(db)
	apiV1.GET("/degradation-rules", degradationRuleH.List)
	apiV1.GET("/degradation-rules/:id", degradationRuleH.Get)
	apiV1.POST("/degradation-rules", degradationRuleH.Create)
	apiV1.PUT("/degradation-rules/:id", degradationRuleH.Update)
	apiV1.DELETE("/degradation-rules/:id", degradationRuleH.Delete)

	// 渠道详情 API（Story 1.4 + 1.5）
	channelDetailH := channeldetailhandler.New(sqlexecClient, probeRepo, prober, probeHistoryRepo, adminClient, channelCache)
	apiV1.GET("/channels/:id/detail", channelDetailH.GetDetail)
	apiV1.POST("/channels/:id/probe", channelDetailH.ManualProbe)
	apiV1.POST("/channels/:id/restore", channelDetailH.RestoreChannel)
	apiV1.POST("/channels/probe-batch", channelDetailH.BatchProbe)

	// 渠道列表 API（C12 follow-up）
	channelListH := channelhandler.New(sqlexecClient, probeRepo)
	apiV1.GET("/channels", channelListH.List)

	// 模型测试 API（Story 5.1）
	mtSvc := modeltestsvc.New(modeltestsvc.Deps{
		SessionRepo: opsdb.NewModelTestSessionRepo(db),
		StepRepo:    opsdb.NewModelTestStepRepo(db),
		ConfigRepo:  opsdb.NewSystemConfigRepo(db),
		Auditor:     audit.New(db),
		Client:      modeltestclient.New(),
		MasterKey:   []byte(cfg.SecretKey),
		Timeout:     time.Duration(cfg.ModelTestTimeoutMs) * time.Millisecond,
		Concurrency: cfg.ModelTestConcurrency,
	})
	mtH := modeltesthandler.NewHandler(mtSvc)
	mtH.Register(apiV1.Group("/modeltest"))

	// 错误聚合 API（Story 2.1-2.3）
	errorRepo := opsdb.NewErrorAggregationRepo(db)
	errorSvc := errorservice.New(errorRepo)
	errorH := errorhandler.New(errorSvc)
	apiV1.GET("/errors", errorH.ListErrors)
	// 报错大屏全局概览（FR-8）：总数 + Top-N 渠道/错误码 + 分桶趋势
	apiV1.GET("/errors/summary", errorH.Summary)

	// 余额监控 API（Story 3.2 + 站点管理）
	balanceH := balancehandler.NewHandler(db, secretMgr, urlValidatorMode(cfg), stationPoller)
	balanceRoute := apiV1.Group("/balance")
	{
		balanceRoute.GET("/stations", balanceH.ListUpstreamStations)
		balanceRoute.POST("/stations", balanceH.CreateStation)
		balanceRoute.PUT("/stations/:id", balanceH.UpdateStation)
		balanceRoute.DELETE("/stations/:id", balanceH.DeleteStation)
		balanceRoute.POST("/stations/:id/poll", balanceH.PollStationNow)
		balanceRoute.PUT("/threshold/:id", balanceH.UpdateBalanceThreshold)
	}

	// 令牌稽核 API（Story 4.1 + 4.2）
	tokenSvc := tokenservice.NewService(sqlexecClient, adminClient)
	tokenH := tokenhandler.New(tokenSvc)
	apiV1.GET("/tokens", tokenH.List)
	apiV1.POST("/tokens/:id/disable", tokenH.Disable)
	apiV1.POST("/tokens/:id/enable", tokenH.Enable)
	apiV1.PUT("/tokens/:id/quota", tokenH.UpdateQuota)

	// Admin 健康 + token 同步 API
	adminH := adminhandler.New(db, secretMgr, cfg)
	apiV1.POST("/admin/sync-mainstation-token", adminH.SyncMainStationToken)
	apiV1.GET("/admin/health", adminH.Health)

	return router
}

// urlValidatorMode 把 ops-site mode 映射为 urlvalidator.Mode。
// 对应 ops-site CLAUDE.md 铁律 #9：prod 严格私网/loopback 拒绝，dev 仅拒云元数据。
func urlValidatorMode(cfg *config.Config) urlvalidator.Mode {
	if cfg.IsDev() {
		return urlvalidator.ModeDev
	}
	return urlvalidator.ModeProd
}

// loginDefaultsHandler 返回登录页预填默认值。
// 安全白名单：仅 dev 模式回传 .env bootstrap 凭据（含 admin 令牌），
// 任何非 dev 模式返回空字段，确保令牌绝不在 prod/release 下离开后端。
func loginDefaultsHandler(cfg *config.Config) gin.HandlerFunc {
	return func(c *gin.Context) {
		var token, uid, url string
		if cfg.IsDev() {
			token = cfg.AdminTokenBootstrap
			uid = cfg.AdminUserIdBootstrap
			url = cfg.MainStationURL
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data": gin.H{
				"token":          token,
				"uid":            uid,
				"mainStationURL": url,
			},
		})
	}
}
