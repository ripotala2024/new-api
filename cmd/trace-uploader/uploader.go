package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// errSessionLocked 表示另一个实例正在追加同一会话。
// 调用方必须把本批记录留在 processing list 里等下一轮，不得 ack。
var errSessionLocked = errors.New("session is being appended by another instance")

// appendMaxAttempts 覆盖「锁过期后被他人抢先追加」这一窄窗口。
const appendMaxAttempts = 3

// Uploader 把一个会话的全部轨迹追加进同一个对象。
type Uploader struct {
	store      traceObjectStore
	locker     sessionLocker
	instanceID string
}

func NewUploader(store traceObjectStore, locker sessionLocker, instanceID string) *Uploader {
	return &Uploader{store: store, locker: locker, instanceID: instanceID}
}

// buildSessionObjectKey 把会话映射到唯一的对象键。
// 格式的唯一真相源在 common.TraceSessionObjectKey，查询侧的 ListObjects 前缀
// 由同一文件导出，两侧因此不可能各自漂移。
func buildSessionObjectKey(tokenID int, tokenName string, sessionCreatedAt time.Time, sessionID string) string {
	return common.TraceSessionObjectKey(tokenID, tokenName, sessionCreatedAt, sessionID)
}

// Upload 把 records 追加到会话对象末尾。
// 拿不到锁时返回 errSessionLocked，调用方应跳过本轮而非视为失败。
func (u *Uploader) Upload(ctx context.Context, tokenID int, tokenName string, sessionCreatedAt time.Time, sessionID string, records []*common.TraceRecord) error {
	if len(records) == 0 {
		return nil
	}

	payload := encodeTraceLines(records)
	if len(payload) == 0 {
		return nil
	}

	key := buildSessionObjectKey(tokenID, tokenName, sessionCreatedAt, sessionID)

	release, acquired := u.locker.Lock(ctx, fmt.Sprintf("%d/%s", tokenID, sessionID))
	defer release()
	if !acquired {
		return fmt.Errorf("%w: %s", errSessionLocked, key)
	}

	return u.appendWithRetry(key, payload, len(records))
}

// appendWithRetry 每次尝试前重新查询追加位置。位置不缓存：OSS 是唯一真相源，
// 进程重启与换 pod 因此天然正确。
func (u *Uploader) appendWithRetry(key string, payload []byte, recordCount int) error {
	var lastErr error

	for attempt := 0; attempt < appendMaxAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt) * time.Second)
		}

		position, err := u.store.Size(key)
		if err != nil {
			if !errors.Is(err, errObjectAbsent) {
				lastErr = err
				continue
			}
			position = 0 // 首次写入
		}

		if _, err := u.store.Append(key, payload, position); err != nil {
			lastErr = err
			continue
		}

		fmt.Printf("Appended %d records to OSS: %s (position %d)\n", recordCount, key, position)
		return nil
	}

	return fmt.Errorf("failed to append after %d attempts: %w", appendMaxAttempts, lastErr)
}

// encodeTraceLines 把记录序列化为 JSONL。单条记录序列化失败只跳过它，
// 不能让一条坏记录拖垮整批。
func encodeTraceLines(records []*common.TraceRecord) []byte {
	var buffer bytes.Buffer
	for _, record := range records {
		line, err := common.Marshal(record)
		if err != nil {
			fmt.Printf("Failed to marshal record: %v\n", err)
			continue
		}
		buffer.Write(line)
		buffer.WriteByte('\n')
	}
	return buffer.Bytes()
}
