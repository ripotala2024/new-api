package balancepoll

import (
	"database/sql"
	"time"

	"gorm.io/gorm"

	"github.com/QuantumNous/new-api/ops-site/internal/repo/opsdb"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/providerclient"
)

type ProviderClient interface {
	QueryBalance(station *opsdb.UpstreamStation) providerclient.BalanceResult
}

type Alerter interface {
	Send(alert interface{}) error
}

type Poller struct {
	db             *gorm.DB
	providerClient ProviderClient
	alerter        Alerter
}

func NewPoller(db *gorm.DB, providerClient ProviderClient, alerter Alerter) *Poller {
	return &Poller{
		db:             db,
		providerClient: providerClient,
		alerter:        alerter,
	}
}

func (p *Poller) PollAll() error {
	var stations []opsdb.UpstreamStation
	if err := p.db.Where("enabled = ?", true).Find(&stations).Error; err != nil {
		return err
	}

	for _, station := range stations {
		p.pollStation(&station, "cron")

		// 避免对上游压力
		time.Sleep(1 * time.Second)
	}

	return nil
}

// PollOne 手动查询单个站点余额（source=manual），写入 balance_history 并返回快照。
// 允许查询 enabled=false 的站点：新建/排障时先验证 token 再启用是常见动线。
func (p *Poller) PollOne(stationID int64) (*opsdb.BalanceHistory, error) {
	var station opsdb.UpstreamStation
	if err := p.db.Where("id = ?", stationID).First(&station).Error; err != nil {
		return nil, err
	}
	return p.pollStation(&station, "manual"), nil
}

// pollStation 查询单站余额并落 balance_history（PollAll / PollOne 共用）。
// 查询失败不返回 error——失败本身是一条带 error_msg 的有效快照。
func (p *Poller) pollStation(station *opsdb.UpstreamStation, source string) *opsdb.BalanceHistory {
	result := p.providerClient.QueryBalance(station)

	history := &opsdb.BalanceHistory{
		StationID: station.ID,
		Ts:        time.Now(),
		Source:    source,
	}

	if result.Error != nil {
		history.ErrorMsg = sql.NullString{String: result.Error.Error(), Valid: true}
	} else {
		history.Quota = sql.NullFloat64{Float64: result.Quota, Valid: true}
		history.UsedQuota = sql.NullFloat64{Float64: result.UsedQuota, Valid: true}
		history.Balance = sql.NullFloat64{Float64: result.Balance, Valid: true}
		history.Currency = sql.NullString{String: result.Currency, Valid: true}

		// 评估状态
		status := p.evaluateStatus(station.ID, result.Balance)
		history.Status = sql.NullString{String: status, Valid: true}

		// 检查状态跳变并触发告警
		p.checkAndAlert(station.ID, station.Name, result.Balance, status)
	}

	p.db.Create(history)
	return history
}
