package controller

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/gin-gonic/gin"
)

var (
	ossClientCache *oss.Client
	ossBucketCache *oss.Bucket
	ossClientMutex sync.Mutex
)

// GetTraces retrieves trace records for a given token and session from OSS
// GET /api/traces/:token_id/:session_id?limit=N
func GetTraces(c *gin.Context) {
	tokenIDStr := c.Param("token_id")
	sessionID := c.Param("session_id")
	limitStr := c.DefaultQuery("limit", "100")

	// Validate token_id
	tokenID, err := strconv.Atoi(tokenIDStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid token_id"})
		return
	}

	// Validate limit
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit < 1 || limit > 1000 {
		limit = 100
	}

	// Initialize OSS client
	if err := ensureOSSClient(); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "OSS not configured: " + err.Error()})
		return
	}

	// Find latest trace file
	ossPath, err := findLatestTraceFile(tokenID, sessionID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "No trace files found: " + err.Error()})
		return
	}

	// Read traces with OSS Range request
	traces, err := readTracesWithRange(ossPath, limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read traces: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token_id":   tokenID,
		"session_id": sessionID,
		"traces":     traces,
		"count":      len(traces),
	})
}

// ensureOSSClient initializes OSS client if not already done (lazy initialization)
func ensureOSSClient() error {
	ossClientMutex.Lock()
	defer ossClientMutex.Unlock()

	if ossClientCache != nil && ossBucketCache != nil {
		return nil
	}

	cfg := common.GetTraceOSSConfig()
	if cfg.Endpoint == "" || cfg.AccessKeyID == "" {
		return fmt.Errorf("OSS credentials not configured (set TRACE_OSS_* env vars)")
	}

	client, err := oss.New(cfg.Endpoint, cfg.AccessKeyID, cfg.AccessKeySecret)
	if err != nil {
		return fmt.Errorf("failed to create OSS client: %w", err)
	}

	bucket, err := client.Bucket(cfg.BucketName)
	if err != nil {
		return fmt.Errorf("failed to get OSS bucket: %w", err)
	}

	ossClientCache = client
	ossBucketCache = bucket
	return nil
}

// findLatestTraceFile finds the most recent trace file for a given token and session
func findLatestTraceFile(tokenID int, sessionID string) (string, error) {
	prefix := fmt.Sprintf("traces/%d/%s/", tokenID, sessionID)

	// List objects with prefix
	marker := ""
	var latestFile string
	var latestTime string

	for {
		lsRes, err := ossBucketCache.ListObjects(oss.Prefix(prefix), oss.Marker(marker), oss.MaxKeys(100))
		if err != nil {
			return "", fmt.Errorf("failed to list OSS objects: %w", err)
		}

		for _, object := range lsRes.Objects {
			// Extract filename: traces/{token}/{session}/{YYYY-MM-DD-HH}-{instance}.jsonl
			parts := strings.Split(object.Key, "/")
			if len(parts) < 4 {
				continue
			}
			filename := parts[len(parts)-1]

			// Extract date-hour part (first 13 chars: YYYY-MM-DD-HH)
			if len(filename) >= 13 {
				dateHour := filename[:13]
				if dateHour > latestTime {
					latestTime = dateHour
					latestFile = object.Key
				}
			}
		}

		if !lsRes.IsTruncated {
			break
		}
		marker = lsRes.NextMarker
	}

	if latestFile == "" {
		return "", fmt.Errorf("no trace files found for token %d session %s", tokenID, sessionID)
	}

	return latestFile, nil
}

// readTracesWithRange reads trace records using OSS Range request (first 100KB)
func readTracesWithRange(ossPath string, limit int) ([]map[string]interface{}, error) {
	// Read first 100KB (enough for ~50-100 trace records)
	rangeSize := int64(102400)

	body, err := ossBucketCache.GetObject(ossPath, oss.Range(0, rangeSize-1))
	if err != nil {
		// If range fails, try reading entire object (for small files)
		body, err = ossBucketCache.GetObject(ossPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read OSS object: %w", err)
		}
	}
	defer body.Close()

	// Read response body
	buf := new(bytes.Buffer)
	_, err = io.Copy(buf, body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// Parse JSONL line by line
	var traces []map[string]interface{}
	scanner := bufio.NewScanner(buf)
	scanBuf := make([]byte, 0, 64*1024)
	scanner.Buffer(scanBuf, 1024*1024) // Allow up to 1MB per line

	for scanner.Scan() && len(traces) < limit {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var trace map[string]interface{}
		if err := json.Unmarshal(line, &trace); err != nil {
			common.SysError(fmt.Sprintf("Failed to parse trace line: %v", err))
			continue
		}

		traces = append(traces, trace)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to scan JSONL: %w", err)
	}

	return traces, nil
}
