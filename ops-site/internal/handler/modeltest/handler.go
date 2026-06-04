package modeltest

import (
	"net/http"

	modeltestsvc "github.com/QuantumNous/new-api/ops-site/internal/service/modeltest"
	"github.com/gin-gonic/gin"
)

// Handler 模型测试 HTTP handler。
type Handler struct {
	svc modeltestsvc.Service
}

// NewHandler 构造 Handler，svc 不能为 nil（由调用方保证）。
func NewHandler(svc modeltestsvc.Service) *Handler {
	return &Handler{svc: svc}
}

// Register 把所有路由注册到指定 RouterGroup 下。
// 调用方保证 group 已挂上鉴权中间件（admin only）。
func (h *Handler) Register(g *gin.RouterGroup) {
	g.POST("/sessions", h.CreateSession)
	g.GET("/sessions", h.ListSessions)
	g.GET("/sessions/:id", h.GetSession)
	g.POST("/sessions/:id/run-llm", h.RunLLM)
	g.PATCH("/sessions/:id/step-result", h.UpdateStepResult)
	g.PATCH("/sessions/:id/final", h.Finalize)
	g.POST("/sessions/:id/clone", h.CloneSession)
	// POST 而非 GET，避免 API key 出现在 server access log 的 query string 中
	g.POST("/sessions/:id/api-key", h.RevealAPIKey)
	g.PATCH("/steps/:step_id", h.UpdateJudgement)
	g.GET("/questions", h.GetQuestions)
	g.PUT("/questions", h.UpdateQuestions)
}

// ---- D2 stub 实现，D3/D4/D5 会删除并替换为真实现 ----

func (h *Handler) notImpl(c *gin.Context) {
	c.JSON(http.StatusNotImplemented, gin.H{
		"code":    "not_implemented",
		"message": "endpoint will be implemented by D3/D4/D5",
	})
}

func (h *Handler) CreateSession(c *gin.Context)    { h.notImpl(c) }
func (h *Handler) ListSessions(c *gin.Context)     { h.notImpl(c) }
func (h *Handler) GetSession(c *gin.Context)       { h.notImpl(c) }
func (h *Handler) RunLLM(c *gin.Context)           { h.notImpl(c) }
func (h *Handler) UpdateStepResult(c *gin.Context) { h.notImpl(c) }
func (h *Handler) Finalize(c *gin.Context)         { h.notImpl(c) }
func (h *Handler) CloneSession(c *gin.Context)     { h.notImpl(c) }
func (h *Handler) RevealAPIKey(c *gin.Context)     { h.notImpl(c) }
func (h *Handler) UpdateJudgement(c *gin.Context)  { h.notImpl(c) }
func (h *Handler) GetQuestions(c *gin.Context)     { h.notImpl(c) }
func (h *Handler) UpdateQuestions(c *gin.Context)  { h.notImpl(c) }
