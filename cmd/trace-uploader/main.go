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
	consumer := NewConsumer(cfg.RedisURL, instanceID)
	aggregator := NewAggregator(cfg.SessionTimeoutSeconds)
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

	// Refresh the liveness heartbeat on its own schedule. Tying it to
	// uploadTicker would let the key expire whenever the upload interval grows
	// past heartbeatTTL (e.g. the recommended 300s), and AdoptOrphans would then
	// see a live instance as dead and steal its in-flight records.
	heartbeatTicker := time.NewTicker(heartbeatInterval)
	defer heartbeatTicker.Stop()

	// Batch consume configuration
	const (
		batchSize  = 100
		idleWait   = 2 * time.Second
	)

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

		case <-heartbeatTicker.C:
			consumer.Heartbeat(ctx)

		case <-uploadTicker.C:
			fmt.Println("Running periodic upload check...")
			uploadStaleSessions(ctx, consumer, aggregator, uploader, cfg.SessionTimeoutSeconds)

		default:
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
			for i, record := range records {
				raw := ""
				if i < len(rawItems) {
					raw = rawItems[i]
				}
				aggregator.Add(record, raw)
			}

			// Check if any sessions are ready for upload after adding new records
			uploadReadySessions(ctx, consumer, aggregator, uploader, cfg.SessionTimeoutSeconds)
		}
	}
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
	for _, sessionID := range sessionIDs {
		records := aggregator.Get(sessionID)
		if len(records) == 0 {
			aggregator.Remove(sessionID)
			continue
		}

		tokenID := records[0].TokenID
		tokenName := records[0].TokenName
		sessionKey := fmt.Sprintf("%d/%s", tokenID, sessionID)

		// 计算会话创建时间为记录中最早的时间戳
		sessionCreatedAt := records[0].Timestamp
		for _, rec := range records {
			if rec.Timestamp.Before(sessionCreatedAt) {
				sessionCreatedAt = rec.Timestamp
			}
		}

		uploadCtx, uploadCancel := context.WithTimeout(ctx, 30*time.Second)
		err := uploader.Upload(uploadCtx, tokenID, tokenName, sessionCreatedAt, sessionID, records)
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
		tokenName := records[0].TokenName
		sessionKey := fmt.Sprintf("%d/%s", tokenID, sessionID)

		// 计算会话创建时间为记录中最早的时间戳
		sessionCreatedAt := records[0].Timestamp
		for _, rec := range records {
			if rec.Timestamp.Before(sessionCreatedAt) {
				sessionCreatedAt = rec.Timestamp
			}
		}

		uploadCtx, uploadCancel := context.WithTimeout(ctx, 30*time.Second)
		err := uploader.Upload(uploadCtx, tokenID, tokenName, sessionCreatedAt, sessionID, records)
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

