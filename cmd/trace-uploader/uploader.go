package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/aliyun/aliyun-oss-go-sdk/oss"
)

// Uploader uploads trace records to Aliyun OSS
type Uploader struct {
	bucket     *oss.Bucket
	instanceID string
}

// NewUploader creates a new OSS uploader
func NewUploader(endpoint, accessKeyID, accessKeySecret, bucketName string) *Uploader {
	client, err := oss.New(endpoint, accessKeyID, accessKeySecret)
	if err != nil {
		panic(fmt.Sprintf("Failed to create OSS client: %v", err))
	}

	bucket, err := client.Bucket(bucketName)
	if err != nil {
		panic(fmt.Sprintf("Failed to get OSS bucket: %v", err))
	}

	// Use hostname as instance ID
	instanceID, _ := os.Hostname()
	if instanceID == "" {
		instanceID = "unknown"
	}

	return &Uploader{
		bucket:     bucket,
		instanceID: instanceID,
	}
}

// Upload uploads a session's trace records to OSS
func (u *Uploader) Upload(ctx context.Context, tokenID int, sessionID string, records []*common.TraceRecord) error {
	if len(records) == 0 {
		return nil
	}

	// Generate JSONL content
	var buffer bytes.Buffer
	for _, record := range records {
		recordJSON, err := json.Marshal(record)
		if err != nil {
			fmt.Printf("Failed to marshal record: %v\n", err)
			continue
		}
		buffer.Write(recordJSON)
		buffer.WriteByte('\n')
	}

	// Generate OSS path: traces/{token_id}/{session_id}/{YYYY-MM-DD-HH}-{instance_id}.jsonl
	now := time.Now()
	dateHour := now.Format("2006-01-02-15")
	ossPath := fmt.Sprintf("traces/%d/%s/%s-%s.jsonl", tokenID, sessionID, dateHour, u.instanceID)

	// Upload to OSS with retry
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}

		err := u.bucket.PutObject(ossPath, bytes.NewReader(buffer.Bytes()))
		if err == nil {
			fmt.Printf("Uploaded %d records to OSS: %s\n", len(records), ossPath)
			return nil
		}

		lastErr = err
	}

	return fmt.Errorf("failed to upload after 3 retries: %w", lastErr)
}
