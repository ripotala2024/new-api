package balance

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/secret"
	"github.com/QuantumNous/new-api/ops-site/internal/service/urlvalidator"
)

// StationPoller 手动余额查询依赖（由 balancepoll.Poller 实现）
type StationPoller interface {
	PollOne(stationID int64) (*opsdb.BalanceHistory, error)
}

type Handler struct {
	db      *gorm.DB
	secrets secret.Manager
	urlMode urlvalidator.Mode
	poller  StationPoller
}

func NewHandler(db *gorm.DB, secrets secret.Manager, urlMode urlvalidator.Mode, poller StationPoller) *Handler {
	return &Handler{db: db, secrets: secrets, urlMode: urlMode, poller: poller}
}

// currentUserID 从 gin.Context 读 auth middleware 注入的用户 ID（int）。
// 缺失时返回 0（audit.UserActor 落 "ops-site:user:0"，便于发现链路问题）。
func currentUserID(c *gin.Context) int {
	return c.GetInt("id")
}
