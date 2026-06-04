package alert

import (
	"context"
	"errors"
)

type Severity string

const (
	SeverityInfo  Severity = "info"
	SeverityWarn  Severity = "warn"
	SeverityError Severity = "error"
)

type Event struct {
	RuleID   string
	DedupKey string
	Severity Severity
	Channels []string
	Title    string
	Body     string
}

type Channel interface {
	Send(ctx context.Context, event Event) error
	Name() string
}

// Dispatcher 告警分发接口
type Dispatcher interface {
	Send(ctx context.Context, event Event) error
}

// Payload 保留 — cron/hooks.go 仍在用 alert.Payload
type Payload struct {
	JobName   string `json:"job_name"`
	LastErr   string `json:"last_err"`
	FailCount int    `json:"fail_count"`
}

var (
	ErrEventTitleRequired = errors.New("alert: event title required")
	ErrEventBodyRequired  = errors.New("alert: event body required")
	ErrChannelsEmpty      = errors.New("alert: channels list empty")
	ErrChannelNotFound    = errors.New("alert: channel not registered")
	ErrPartialFailure     = errors.New("alert: partial channel failure")
	ErrAllChannelsFailed  = errors.New("alert: all channels failed")
)
