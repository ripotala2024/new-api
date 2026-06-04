package probe

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
	"github.com/QuantumNous/new-api/ops-site/internal/upstream/adminclient"
)

var (
	ErrDisablerShutdown = errors.New("disabler is shutdown")
	ErrQueueFull        = errors.New("disabler queue is full")
)

type disableJob struct {
	channelID int
	hit       RuleHit
}

type Disabler struct {
	adminClient *adminclient.Client
	cache       *ChannelCache
	auditor     audit.Auditor
	alerter     alert.Dispatcher
	hitChan     chan disableJob
	queueSize   int
	workerCount int
	wg          sync.WaitGroup
	ctx         context.Context
	cancel      context.CancelFunc
}

// 占位使用，防止 goimports 移除导入
var _ = fmt.Sprint
var _ = time.Now
var _ = backoff.NewExponentialBackOff
