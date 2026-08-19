package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
)

// newOSSBucket 建立 OSS 连接。配置错误属于启动期致命问题，直接退出比
// 带着坏配置跑起来更好。
func newOSSBucket(cfg *Config) *oss.Bucket {
	client, err := oss.New(cfg.OSSEndpoint, cfg.OSSAccessKeyID, cfg.OSSAccessKeySecret)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create OSS client: %v\n", err)
		os.Exit(1)
	}
	bucket, err := client.Bucket(cfg.OSSBucket)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get OSS bucket %s: %v\n", cfg.OSSBucket, err)
		os.Exit(1)
	}
	return bucket
}

func main() {
	// Load configuration
	cfg, err := LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load config: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Starting trace uploader, upload interval: %d seconds\n", cfg.UploadIntervalSeconds)

	// Use TRACE_INSTANCE_ID if set (stable across pod restarts in StatefulSet),
	// otherwise fall back to hostname.
	instanceID := os.Getenv("TRACE_INSTANCE_ID")
	if instanceID == "" {
		instanceID, _ = os.Hostname()
	}
	if instanceID == "" {
		instanceID = "unknown"
	}

	// Create context with cancellation
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Initialize components
	consumer := NewConsumer(cfg.RedisURL, instanceID, cfg.QueueKey)
	aggregator := NewAggregator(cfg)
	uploader := NewUploader(
		newOSSObjectStore(newOSSBucket(cfg)),
		newRedisSessionLocker(consumer.Client()),
		instanceID,
	)

	// Crash recovery: reclaim any records left in processing list from previous run
	recoverPending(ctx, consumer, aggregator)

	// Adopt orphaned processing lists from dead instances (hostname changed)
	adoptOrphans(ctx, consumer, aggregator)

	// Initial heartbeat
	consumer.Heartbeat(ctx)

	// Setup graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	// Start upload ticker (fallback trigger)
	uploadTicker := time.NewTicker(time.Duration(cfg.UploadIntervalSeconds) * time.Second)
	defer uploadTicker.Stop()

	// Refresh the liveness heartbeat from a dedicated goroutine.
	//
	// A ticker case in the main select cannot keep this promise: the loop's own
	// work is synchronous, and doUploadSessions walks its targets serially at up
	// to 30s each. A handful of slow OSS uploads therefore blocks the select for
	// longer than heartbeatTTL, the key expires, and AdoptOrphans steals the
	// in-flight records of an instance that is still running. A ticker firing on
	// time does not help while nothing is reading its channel.
	go runHeartbeat(ctx, consumer)

	// Batch consume configuration
	const (
		batchSize = 100
		idleWait  = 2 * time.Second
	)

	// The watermark branch runs on every loop iteration, so an unthrottled log
	// would flood stderr and hide the flush progress it is meant to show.
	var lastWatermarkLog time.Time

	fmt.Println("Trace uploader started, waiting for records...")

	// Main loop
	for {
		select {
		case <-ctx.Done():
			fmt.Println("Context cancelled, shutting down...")
			return

		case <-sigChan:
			fmt.Println("Received shutdown signal, flushing pending records...")
			flushAllSessions(ctx, consumer, aggregator, uploader)
			fmt.Println("Shutdown complete")
			return

		case <-uploadTicker.C:
			fmt.Println("Running periodic upload check...")
			uploadStaleSessions(ctx, consumer, aggregator, uploader, cfg.SessionTimeoutSeconds)

		default:
			// Back-pressure: above the watermark, drain before taking more work.
			// Claiming here would keep growing memory that is already at its
			// ceiling; unclaimed records wait in Redis without loss.
			if shouldPauseClaim(aggregator) {
				logWatermarkPause(aggregator, cfg.AggregatorMaxBytes, &lastWatermarkLog)
				targets := watermarkFlushTargets(aggregator, cfg.SessionTimeoutSeconds)
				if len(targets) == 0 {
					// Nothing to drain: bytes are accounted but no session holds
					// them. Sleeping avoids a hot spin on an unresolvable state.
					time.Sleep(idleWait)
					continue
				}
				before := aggregator.TotalBytes()
				doUploadSessions(ctx, consumer, aggregator, uploader, targets)
				// Uploads can legitimately make no progress — every target may be
				// locked by another instance. Without this check the loop would
				// spin hot on the watermark, burning CPU and hammering Redis
				// while waiting for the other instance to release the session.
				if aggregator.TotalBytes() >= before {
					time.Sleep(idleWait)
				}
				continue
			}

			// Batch consume from Redis
			records, rawItems, err := consumer.ConsumeBatch(ctx, batchSize)
			if err != nil {
				if err == ErrQueueEmpty {
					// Nothing to do — sleep briefly to avoid busy-loop
					time.Sleep(idleWait)
					continue
				}
				fmt.Fprintf(os.Stderr, "Consume error: %v\n", err)
				time.Sleep(idleWait)
				continue
			}

			// Add all records to aggregator with their raw JSON for precise ack
			// and collect sessions that hit a per-session bound. Without acting
			// on the flag, a session under a steady stream would only flush on
			// idle timeout and grow past its ceiling in the meantime.
			readyByBound := make(map[string]struct{})
			for i, record := range records {
				raw := ""
				if i < len(rawItems) {
					raw = rawItems[i]
				}
				if aggregator.Add(record, raw) {
					readyByBound[record.SessionID] = struct{}{}
				}
			}

			if len(readyByBound) > 0 {
				bounded := make([]string, 0, len(readyByBound))
				for sessionID := range readyByBound {
					bounded = append(bounded, sessionID)
				}
				doUploadSessions(ctx, consumer, aggregator, uploader, bounded)
			}

			// Check if any sessions are ready for upload after adding new records
			uploadReadySessions(ctx, consumer, aggregator, uploader, cfg.SessionTimeoutSeconds)
		}
	}
}

// uploadRoundBudget caps how long one flush round keeps the main loop away from
// its select. Heartbeats no longer depend on the loop, but SIGTERM handling and
// the ticker cases still do: an unbudgeted round makes shutdown appear hung and
// delays the periodic upload check. It is deliberately shorter than
// heartbeatInterval so the loop cycles several times per heartbeat.
const uploadRoundBudget = 15 * time.Second

// runHeartbeat refreshes the liveness key until ctx is cancelled.
//
// It writes once before the first tick: the previous instance's key may already
// be near expiry when this one starts, and waiting a full interval leaves a
// window where a live instance looks dead.
func runHeartbeat(ctx context.Context, consumer *Consumer) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	consumer.Heartbeat(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			consumer.Heartbeat(ctx)
		}
	}
}

// watermarkLogInterval throttles the back-pressure warning.
const watermarkLogInterval = 10 * time.Second

// logWatermarkPause reports back-pressure at most once per interval.
func logWatermarkPause(aggregator *Aggregator, limit int64, last *time.Time) {
	if time.Since(*last) < watermarkLogInterval {
		return
	}
	*last = time.Now()
	fmt.Fprintf(os.Stderr,
		"WARNING: aggregator above watermark (%d/%d bytes), pausing claim to flush\n",
		aggregator.TotalBytes(), limit)
}

// shouldPauseClaim reports whether the loop must stop pulling new records.
//
// The loop used to consume unconditionally, which left the aggregator's ceilings
// as dead code: buffered memory grew past the watermark because nothing ever
// applied back-pressure. Records stay safely in Redis while claim is paused.
func shouldPauseClaim(aggregator *Aggregator) bool {
	return aggregator.IsAboveWatermark()
}

// watermarkFlushTargets picks which sessions to drain while above the watermark.
//
// Pausing claim alone would deadlock: nothing drains the buffer, so the loop
// would sit at the watermark forever. Stale sessions are preferred because they
// are already due for upload, but at the watermark sessions are typically all
// still active and the stale set is empty exactly when pressure is highest —
// hence the drain-all fallback, which trades extra small OSS objects for
// actually releasing memory.
func watermarkFlushTargets(aggregator *Aggregator, timeout int) []string {
	if stale := aggregator.GetStaleSessions(timeout); len(stale) > 0 {
		return stale
	}
	return aggregator.GetAllSessions()
}

// recoverPending reclaims records left in the processing list from a previous crash.
func recoverPending(ctx context.Context, consumer *Consumer, aggregator *Aggregator) {
	records, rawItems, err := consumer.RecoverPending(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to recover pending records: %v\n", err)
		return
	}
	if len(records) == 0 {
		return
	}

	fmt.Printf("Recovered %d pending records from previous run\n", len(records))
	for i, record := range records {
		raw := ""
		if i < len(rawItems) {
			raw = rawItems[i]
		}
		aggregator.Add(record, raw)
	}
	// Don't Ack yet — they'll be acked after successful upload
}

// adoptOrphans takes over processing lists from dead instances whose heartbeat
// has expired (e.g. pod got a new hostname after OOMKill or rolling update).
func adoptOrphans(ctx context.Context, consumer *Consumer, aggregator *Aggregator) {
	records, rawItems, err := consumer.AdoptOrphans(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to adopt orphans: %v\n", err)
		return
	}
	if len(records) == 0 {
		return
	}

	fmt.Printf("Adopted %d orphaned records into aggregator\n", len(records))
	for i, record := range records {
		raw := ""
		if i < len(rawItems) {
			raw = rawItems[i]
		}
		aggregator.Add(record, raw)
	}
}

// uploadReadySessions uploads sessions that have been inactive longer than timeout.
func uploadReadySessions(ctx context.Context, consumer *Consumer, aggregator *Aggregator, uploader *Uploader, timeout int) {
	staleSessions := aggregator.GetStaleSessions(timeout)
	if len(staleSessions) == 0 {
		return
	}
	doUploadSessions(ctx, consumer, aggregator, uploader, staleSessions)
}

// uploadStaleSessions uploads sessions that haven't received new records for a while.
func uploadStaleSessions(ctx context.Context, consumer *Consumer, aggregator *Aggregator, uploader *Uploader, timeout int) {
	staleSessions := aggregator.GetStaleSessions(timeout)
	if len(staleSessions) == 0 {
		return
	}
	fmt.Printf("Found %d stale sessions to upload\n", len(staleSessions))
	doUploadSessions(ctx, consumer, aggregator, uploader, staleSessions)
}

// doUploadSessions uploads the given sessions and acks only the uploaded
// records from the processing list (not the entire list).
func doUploadSessions(ctx context.Context, consumer *Consumer, aggregator *Aggregator, uploader *Uploader, sessionIDs []string) {
	doUploadSessionsWithBudget(ctx, consumer, aggregator, uploader, sessionIDs, uploadRoundBudget)
}

// doUploadSessionsWithBudget stops starting new uploads once budget is spent.
//
// The target list is unbounded — watermarkFlushTargets falls back to every live
// session — and each upload can take up to 30s, so an unbudgeted round keeps the
// caller blocked for len(targets)*30s. Leftover sessions are not lost: they stay
// in the aggregator and in Redis's processing list, and the next round picks them
// up. A budget of 0 or less means unlimited, which shutdown relies on.
func doUploadSessionsWithBudget(ctx context.Context, consumer *Consumer, aggregator *Aggregator, uploader *Uploader, sessionIDs []string, budget time.Duration) {
	started := time.Now()
	for i, sessionID := range sessionIDs {
		// Checked before each upload rather than after, so the budget bounds
		// what this round *starts*; a single upload still runs to its own 30s
		// timeout. i > 0 guarantees forward progress: with a tiny budget the
		// first session must still be attempted or nothing ever uploads.
		if budget > 0 && i > 0 && time.Since(started) >= budget {
			fmt.Printf("Upload round budget spent after %d/%d sessions, resuming next round\n", i, len(sessionIDs))
			return
		}

		records := aggregator.Get(sessionID)
		if len(records) == 0 {
			aggregator.Remove(sessionID)
			continue
		}

		tokenID := records[0].TokenID
		sessionKey := fmt.Sprintf("%d/%s", tokenID, sessionID)

		uploadCtx, uploadCancel := context.WithTimeout(ctx, 30*time.Second)
		err := uploader.Upload(uploadCtx, tokenID, sessionID, records)
		uploadCancel()

		if err != nil {
			// 锁竞争是预期状态：另一实例正在写同一会话。本批留在
			// aggregator 与 processing list 中，下一轮 tick 重试。
			if errors.Is(err, errSessionLocked) {
				continue
			}
			fmt.Printf("Failed to upload session %s: %v\n", sessionKey, err)
		} else {
			fmt.Printf("Successfully uploaded %d records for session %s\n", len(records), sessionKey)
			rawItems := aggregator.Remove(sessionID)
			// Precisely ack only these records from processing list
			if len(rawItems) > 0 {
				if ackErr := consumer.AckRecords(ctx, rawItems); ackErr != nil {
					fmt.Printf("Warning: failed to ack records for session %s: %v\n", sessionKey, ackErr)
				}
			}
		}
	}
}

// flushAllSessions uploads all pending sessions (called on shutdown).
func flushAllSessions(ctx context.Context, consumer *Consumer, aggregator *Aggregator, uploader *Uploader) {
	allSessions := aggregator.GetAllSessions()
	if len(allSessions) == 0 {
		// Nothing in aggregator — clear any empty processing list
		_ = consumer.AckAll(ctx)
		return
	}

	fmt.Printf("Flushing %d pending sessions...\n", len(allSessions))

	for _, sessionID := range allSessions {
		records := aggregator.Get(sessionID)
		if len(records) == 0 {
			continue
		}

		tokenID := records[0].TokenID
		sessionKey := fmt.Sprintf("%d/%s", tokenID, sessionID)

		uploadCtx, uploadCancel := context.WithTimeout(ctx, 30*time.Second)
		err := uploader.Upload(uploadCtx, tokenID, sessionID, records)
		uploadCancel()

		if err != nil {
			if errors.Is(err, errSessionLocked) {
				// 关机时被别的实例占着锁：记录留在 processing list，
				// 由那个实例或下次启动恢复。
				continue
			}
			fmt.Printf("Failed to flush session %s: %v\n", sessionKey, err)
			// On failure, records stay in processing list for next startup recovery
		} else {
			fmt.Printf("Successfully flushed %d records for session %s\n", len(records), sessionKey)
			rawItems := aggregator.Remove(sessionID)
			if len(rawItems) > 0 {
				if ackErr := consumer.AckRecords(ctx, rawItems); ackErr != nil {
					fmt.Printf("Warning: failed to ack records for session %s: %v\n", sessionKey, ackErr)
				}
			}
		}
	}
}
