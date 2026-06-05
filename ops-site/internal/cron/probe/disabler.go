package probe

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/ops-site/internal/alert"
	"github.com/QuantumNous/new-api/ops-site/internal/audit"
)

var (
	ErrDisablerShutdown = errors.New("disabler is shutdown")
	ErrQueueFull        = errors.New("disabler queue is full")
)

// AdminClient 接口抽象（方便测试）
type AdminClient interface {
	DisableChannel(ctx context.Context, channelID int, reason string) error
}

type disableJob struct {
	channelID int
	hit       RuleHit
}

type Disabler struct {
	adminClient AdminClient
	cache       ChannelCache
	auditor     audit.Auditor
	alerter     alert.Dispatcher
	hitChan     chan disableJob
	queueSize   int
	workerCount int
	wg          sync.WaitGroup
	ctx         context.Context
	cancel      context.CancelFunc
}

func NewDisabler(
	adminClient AdminClient,
	cache ChannelCache,
	auditor audit.Auditor,
	alerter alert.Dispatcher,
	workerCount int,
	queueSize int,
) *Disabler {
	// 参数校验
	if workerCount <= 0 {
		workerCount = 1
	}
	if queueSize <= 0 {
		queueSize = 100
	}

	ctx, cancel := context.WithCancel(context.Background())
	return &Disabler{
		adminClient: adminClient,
		cache:       cache,
		auditor:     auditor,
		alerter:     alerter,
		hitChan:     make(chan disableJob, queueSize),
		queueSize:   queueSize,
		workerCount: workerCount,
		ctx:         ctx,
		cancel:      cancel,
	}
}

func (d *Disabler) Start() {
	for i := 0; i < d.workerCount; i++ {
		d.wg.Add(1)
		go d.worker()
	}
}

func (d *Disabler) worker() {
	defer d.wg.Done()
	for {
		select {
		case job := <-d.hitChan:
			d.handleJob(d.ctx, job)
		case <-d.ctx.Done():
			return
		}
	}
}

func (d *Disabler) Submit(channelID int, hit RuleHit) error {
	select {
	case d.hitChan <- disableJob{channelID: channelID, hit: hit}:
		return nil
	case <-d.ctx.Done():
		return ErrDisablerShutdown
	default:
		// Queue full, send alert but don't block
		d.alerter.Send(context.Background(), alert.Event{
			Severity: alert.SeverityWarn,
			Title:    "Disabler queue full",
			Body:     fmt.Sprintf("Queue size: %d, dropping job for channel %d", d.queueSize, channelID),
			DedupKey: "disabler:queue-full",
			Channels: []string{"default"},
		})
		return ErrQueueFull
	}
}

func (d *Disabler) retryWithBackoff(ctx context.Context, operation func() error) error {
	exponentialBackoff := backoff.NewExponentialBackOff()
	exponentialBackoff.InitialInterval = 1 * time.Second
	exponentialBackoff.Multiplier = 2.0
	exponentialBackoff.MaxInterval = 4 * time.Second
	exponentialBackoff.MaxElapsedTime = 0 // 由 WithMaxRetries 控制

	// 最多重试 2 次（加上首次调用共 3 次尝试）
	retryBackoff := backoff.WithMaxRetries(exponentialBackoff, 2)
	retryBackoff = backoff.WithContext(retryBackoff, ctx)

	return backoff.Retry(operation, retryBackoff)
}

func (d *Disabler) handleJob(ctx context.Context, job disableJob) {
	// 构造禁用原因
	reason := fmt.Sprintf("规则 [%s] 触发自动禁用", job.hit.RuleName)

	// 尝试禁用渠道（带重试）
	err := d.retryWithBackoff(ctx, func() error {
		return d.adminClient.DisableChannel(ctx, job.channelID, reason)
	})

	if err == nil {
		// 成功路径
		// C4 修复：立即失效缓存，防下一轮 probe tick 继续读到旧"启用"状态
		d.cache.Invalidate()

		// 序列化 context（使用 common.Marshal 避免 JSON 注入）
		contextData := map[string]interface{}{
			"rule_id":   job.hit.RuleID,
			"rule_name": job.hit.RuleName,
			"detail":    job.hit.Detail,
		}
		contextJSON, _ := common.Marshal(contextData)

		if err := d.auditor.Write(
			ctx,
			audit.AutoActor(fmt.Sprintf("%d", job.hit.RuleID)).String(),
			"disable",
			"channel",
			fmt.Sprintf("%d", job.channelID),
			"", // beforeJSON
			"", // afterJSON
			string(contextJSON),
		); err != nil {
			// 审计失败记录日志（不阻塞告警）
			// TODO: 使用项目日志框架
			fmt.Printf("auditor.Write failed: %v\n", err)
		}

		if err := d.alerter.Send(ctx, alert.Event{
			Severity: alert.SeverityWarn,
			Title:    fmt.Sprintf("渠道 %d 已自动禁用", job.channelID),
			Body:     reason,
			DedupKey: fmt.Sprintf("channel:%d:auto-disabled", job.channelID),
			Channels: []string{"default"},
		}); err != nil {
			// 告警失败记录日志
			fmt.Printf("alerter.Send failed: %v\n", err)
		}
	} else {
		// 失败路径（3 次重试全失败）
		contextData := map[string]interface{}{
			"rule_id":  job.hit.RuleID,
			"error":    err.Error(),
			"attempts": 3,
		}
		contextJSON, _ := common.Marshal(contextData)

		if err := d.auditor.Write(
			ctx,
			audit.AutoActor(fmt.Sprintf("%d", job.hit.RuleID)).String(),
			"disable_failed",
			"channel",
			fmt.Sprintf("%d", job.channelID),
			"", // beforeJSON
			"", // afterJSON
			string(contextJSON),
		); err != nil {
			fmt.Printf("auditor.Write failed: %v\n", err)
		}

		if err := d.alerter.Send(ctx, alert.Event{
			Severity: alert.SeverityError,
			Title:    fmt.Sprintf("渠道 %d 自动禁用失败", job.channelID),
			Body:     fmt.Sprintf("重试 3 次后仍失败: %v", err),
			DedupKey: fmt.Sprintf("channel:%d:auto-disable-failed", job.channelID),
			Channels: []string{"default"},
		}); err != nil {
			fmt.Printf("alerter.Send failed: %v\n", err)
		}
	}
}

func (d *Disabler) Shutdown(timeout time.Duration) error {
	d.cancel() // 停止接收新任务

	done := make(chan struct{})
	go func() {
		d.wg.Wait() // 等待所有 worker 完成
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("disabler shutdown timeout after %v", timeout)
	}
}
