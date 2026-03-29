package monitor

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/QuantumNous/new-api-panel/internal/store"
	"github.com/jmoiron/sqlx"
)

// ClassifiedError 分级后的错误
type ClassifiedError struct {
	store.ErrorLog
	Level     int       `json:"level"`
	ErrorInfo ErrorInfo `json:"error_info"`
}

type PollerConfig struct {
	PGDB                      *sqlx.DB
	SQLiteDB                  *sqlx.DB
	Interval                  time.Duration
	FrequencyUpgradeWindow    time.Duration
	FrequencyUpgradeThreshold int
}

type Poller struct {
	pgDB       *sqlx.DB
	sqliteDB   *sqlx.DB
	classifier *Classifier
	escalator  *Escalator
	interval   time.Duration
	lastSeenID int
	mu         sync.RWMutex
	listeners  []chan ClassifiedError
	stopCh     chan struct{}
}

func NewPoller(cfg PollerConfig) *Poller {
	classifier := NewClassifier(cfg.SQLiteDB)
	escalator := NewEscalator(cfg.FrequencyUpgradeWindow, cfg.FrequencyUpgradeThreshold)

	return &Poller{
		pgDB:       cfg.PGDB,
		sqliteDB:   cfg.SQLiteDB,
		classifier: classifier,
		escalator:  escalator,
		interval:   cfg.Interval,
		listeners:  make([]chan ClassifiedError, 0),
		stopCh:     make(chan struct{}),
	}
}

func (p *Poller) Subscribe() chan ClassifiedError {
	ch := make(chan ClassifiedError, 100)
	p.mu.Lock()
	p.listeners = append(p.listeners, ch)
	p.mu.Unlock()
	return ch
}

func (p *Poller) Unsubscribe(ch chan ClassifiedError) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, l := range p.listeners {
		if l == ch {
			p.listeners = append(p.listeners[:i], p.listeners[i+1:]...)
			close(ch)
			return
		}
	}
}

func (p *Poller) Start() {
	var maxID int
	p.pgDB.Get(&maxID, "SELECT COALESCE(MAX(id), 0) FROM logs WHERE type = 5")
	p.lastSeenID = maxID
	log.Printf("[monitor] poller started, last_seen_id=%d, interval=%s", maxID, p.interval)

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			p.poll()
		case <-p.stopCh:
			log.Println("[monitor] poller stopped")
			return
		}
	}
}

func (p *Poller) Stop() {
	close(p.stopCh)
}

func (p *Poller) poll() {
	logs, err := store.FetchNewErrors(p.pgDB, p.lastSeenID)
	if err != nil {
		log.Printf("[monitor] poll error: %v", err)
		return
	}
	if len(logs) == 0 {
		return
	}

	for _, el := range logs {
		info := parseErrorInfo(el)
		info.Message = el.Content

		level := p.classifier.Classify(&info)
		level = p.escalator.Check(el.ChannelID, level)

		ce := ClassifiedError{
			ErrorLog:  el,
			Level:     level,
			ErrorInfo: info,
		}

		p.mu.RLock()
		for _, ch := range p.listeners {
			select {
			case ch <- ce:
			default:
			}
		}
		p.mu.RUnlock()

		if el.ID > p.lastSeenID {
			p.lastSeenID = el.ID
		}
	}

	log.Printf("[monitor] polled %d new errors, last_id=%d", len(logs), p.lastSeenID)
}

func parseErrorInfo(el store.ErrorLog) ErrorInfo {
	var info ErrorInfo
	if el.Other != "" {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(el.Other), &m); err == nil {
			if v, ok := m["error_code"].(string); ok {
				info.ErrorCode = v
			}
			if v, ok := m["error_type"].(string); ok {
				info.ErrorType = v
			}
			if v, ok := m["status_code"].(float64); ok {
				info.StatusCode = int(v)
			}
			if v, ok := m["channel_id"].(float64); ok {
				info.ChannelID = int(v)
			}
		}
	}
	return info
}
