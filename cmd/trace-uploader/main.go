package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	// Load configuration
	cfg, err := LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load config: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Starting trace uploader, upload interval: %d seconds\n", cfg.UploadIntervalSeconds)

	// Create context with cancellation
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Initialize components
	consumer := NewConsumer(cfg.RedisURL)
	aggregator := NewAggregator(cfg.SessionTimeoutSeconds)
	uploader := NewUploader(
		cfg.OSSEndpoint,
		cfg.OSSAccessKeyID,
		cfg.OSSAccessKeySecret,
		cfg.OSSBucket,
	)

	// Setup graceful shutdown
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	// Start upload ticker (fallback trigger)
	uploadTicker := time.NewTicker(time.Duration(cfg.UploadIntervalSeconds) * time.Second)
	defer uploadTicker.Stop()

	fmt.Println("Trace uploader started, waiting for records...")

	// Main loop
	for {
		select {
		case <-ctx.Done():
			fmt.Println("Context cancelled, shutting down...")
			return

		case <-sigChan:
			fmt.Println("Received shutdown signal, flushing pending records...")
			// Flush all pending sessions
			flushAllSessions(aggregator, uploader)
			fmt.Println("Shutdown complete")
			return

		case <-uploadTicker.C:
			// Periodic fallback: upload sessions that haven't received new records
			fmt.Println("Running periodic upload check...")
			uploadStaleSessions(aggregator, uploader, cfg.SessionTimeoutSeconds)

		default:
			// Try to consume one record from Redis (blocking with timeout)
			record, err := consumer.ConsumeOne(ctx, 5*time.Second)
			if err != nil {
				// BLPOP already removed the record, so a parse failure silently
				// drops it. Log anything that is not an idle queue.
				if !errors.Is(err, ErrQueueEmpty) {
					fmt.Fprintf(os.Stderr, "Dropped trace record: %v\n", err)
				}
				continue
			}

			// Add to aggregator
			aggregator.Add(record)

			// Check if session should be uploaded
			sessionKey := fmt.Sprintf("%d/%s", record.TokenID, record.SessionID)
			if aggregator.ShouldUpload(record.SessionID, cfg.SessionTimeoutSeconds) {
				fmt.Printf("Uploading session: %s\n", sessionKey)
				records := aggregator.Get(record.SessionID)
				if len(records) > 0 {
					err := uploader.Upload(ctx, record.TokenID, record.SessionID, records)
					if err != nil {
						fmt.Printf("Failed to upload session %s: %v\n", sessionKey, err)
						// Don't remove from aggregator on failure, will retry on next trigger
					} else {
						fmt.Printf("Successfully uploaded %d records for session %s\n", len(records), sessionKey)
						aggregator.Remove(record.SessionID)
					}
				}
			}
		}
	}
}

// uploadStaleSessions uploads sessions that haven't received new records for a while
func uploadStaleSessions(aggregator *Aggregator, uploader *Uploader, timeout int) {
	staleSessions := aggregator.GetStaleSessions(timeout)
	if len(staleSessions) == 0 {
		return
	}

	fmt.Printf("Found %d stale sessions to upload\n", len(staleSessions))

	for _, sessionID := range staleSessions {
		records := aggregator.Get(sessionID)
		if len(records) == 0 {
			continue
		}

		tokenID := records[0].TokenID
		sessionKey := fmt.Sprintf("%d/%s", tokenID, sessionID)

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := uploader.Upload(ctx, tokenID, sessionID, records)
		cancel()

		if err != nil {
			fmt.Printf("Failed to upload stale session %s: %v\n", sessionKey, err)
		} else {
			fmt.Printf("Successfully uploaded %d records for stale session %s\n", len(records), sessionKey)
			aggregator.Remove(sessionID)
		}
	}
}

// flushAllSessions uploads all pending sessions (called on shutdown)
func flushAllSessions(aggregator *Aggregator, uploader *Uploader) {
	allSessions := aggregator.GetAllSessions()
	if len(allSessions) == 0 {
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

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := uploader.Upload(ctx, tokenID, sessionID, records)
		cancel()

		if err != nil {
			fmt.Printf("Failed to flush session %s: %v\n", sessionKey, err)
		} else {
			fmt.Printf("Successfully flushed %d records for session %s\n", len(records), sessionKey)
		}
	}
}
