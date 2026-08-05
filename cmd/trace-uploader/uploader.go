package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
)

// Uploader uploads trace records to Aliyun OSS
type Uploader struct {
	client     *oss.Client
	bucket     *oss.Bucket
	instanceID string
	maxRetries int
}

// NewUploader creates a new OSS uploader
func NewUploader(endpoint, accessKeyID, accessKeySecret, bucketName, instanceID string) (*Uploader, error) {
	client, err := oss.New(endpoint, accessKeyID, accessKeySecret)
	if err != nil {
		return nil, fmt.Errorf("failed to create OSS client: %w", err)
	}

	bucket, err := client.Bucket(bucketName)
	if err != nil {
		return nil, fmt.Errorf("failed to get OSS bucket: %w", err)
	}

	return &Uploader{
		client:     client,
		bucket:     bucket,
		instanceID: instanceID,
		maxRetries: 3,
	}, nil
}

// GenerateJSONL converts trace records to JSONL format (one JSON object per line)
func (u *Uploader) GenerateJSONL(records []*TraceRecord) ([]byte, error) {
	var buffer bytes.Buffer

	for _, record := range records {
		recordJSON, err := json.Marshal(record)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal record: %w", err)
		}
		buffer.Write(recordJSON)
		buffer.WriteByte('\n')
	}

	return buffer.Bytes(), nil
}

// GenerateOSSPath generates OSS object path: traces/{token_id}/{session_id}/{YYYY-MM-DD-HH}-{instance_id}.jsonl
func (u *Uploader) GenerateOSSPath(tokenID int, sessionID string, timestamp time.Time) string {
	dateHour := timestamp.Format("2006-01-02-15")
	return fmt.Sprintf("traces/%d/%s/%s-%s.jsonl", tokenID, sessionID, dateHour, u.instanceID)
}

// UploadSession uploads a session's trace records to OSS with retry logic
func (u *Uploader) UploadSession(ctx context.Context, tokenID int, sessionID string, records []*TraceRecord) error {
	if len(records) == 0 {
		return nil
	}

	// Generate JSONL content
	jsonlBytes, err := u.GenerateJSONL(records)
	if err != nil {
		return fmt.Errorf("failed to generate JSONL: %w", err)
	}

	// Generate OSS path (use first record's timestamp)
	ossPath := u.GenerateOSSPath(tokenID, sessionID, records[0].Timestamp)

	// Upload with retry
	var lastErr error
	for attempt := 0; attempt < u.maxRetries; attempt++ {
		if attempt > 0 {
			log.Printf("Retry %d/%d for session %s", attempt, u.maxRetries, sessionID)
			time.Sleep(time.Duration(attempt) * time.Second)
		}

		err = u.bucket.PutObject(ossPath, bytes.NewReader(jsonlBytes))
		if err == nil {
			log.Printf("Successfully uploaded session %s to OSS: %s (%d records, %d bytes)",
				sessionID, ossPath, len(records), len(jsonlBytes))
			return nil
		}

		lastErr = err
		log.Printf("Failed to upload session %s (attempt %d/%d): %v", sessionID, attempt+1, u.maxRetries, err)
	}

	return fmt.Errorf("failed to upload after %d retries: %w", u.maxRetries, lastErr)
}
