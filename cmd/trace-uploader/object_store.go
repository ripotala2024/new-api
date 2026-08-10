package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
)

// errObjectAbsent 表示对象尚未创建，调用方应从位置 0 开始追加。
var errObjectAbsent = errors.New("trace object does not exist")

// errPositionMismatch 表示本地持有的追加位置已过期（其他写者抢先追加）。
// 调用方应重新查询长度后重试，不应放弃本批记录。
var errPositionMismatch = errors.New("append position mismatch")

// traceObjectStore 抽象「按位置追加」的对象存储。
// 只暴露两个方法：调用方无需了解 OSS 的 header 语义与错误码。
type traceObjectStore interface {
	// Size 返回对象当前字节数，即下一次追加的位置。
	// 对象不存在时返回 errObjectAbsent。
	Size(key string) (int64, error)
	// Append 在 position 处追加 data，返回下一次可用的追加位置。
	// position 与对象实际长度不符时返回 errPositionMismatch。
	Append(key string, data []byte, position int64) (int64, error)
}

type ossObjectStore struct {
	bucket *oss.Bucket
}

func newOSSObjectStore(bucket *oss.Bucket) *ossObjectStore {
	return &ossObjectStore{bucket: bucket}
}

func (s *ossObjectStore) Size(key string) (int64, error) {
	header, err := s.bucket.GetObjectDetailedMeta(key)
	if err != nil {
		return 0, classifyOSSError(err)
	}
	raw := header.Get(http.CanonicalHeaderKey("Content-Length"))
	if raw == "" {
		return 0, nil
	}
	size, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("unparseable Content-Length %q: %w", raw, err)
	}
	return size, nil
}

func (s *ossObjectStore) Append(key string, data []byte, position int64) (int64, error) {
	next, err := s.bucket.AppendObject(key, bytes.NewReader(data), position)
	if err != nil {
		return 0, classifyOSSError(err)
	}
	return next, nil
}

// classifyOSSError 把 OSS 的 HTTP 错误翻译成调用方需要区分的两种语义。
// 其余错误原样透传，保留原始信息供日志排查。
//
// SDK 在不同调用路径上返回值型与指针型两种 ServiceError，两种都要能识别。
func classifyOSSError(err error) error {
	if err == nil {
		return nil
	}

	var svcErr oss.ServiceError
	if errors.As(err, &svcErr) {
		return classifyOSSServiceError(err, svcErr)
	}

	var svcErrPtr *oss.ServiceError
	if errors.As(err, &svcErrPtr) && svcErrPtr != nil {
		return classifyOSSServiceError(err, *svcErrPtr)
	}

	return err
}

func classifyOSSServiceError(original error, svcErr oss.ServiceError) error {
	switch {
	case svcErr.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w: %s", errObjectAbsent, svcErr.Code)
	case svcErr.Code == "PositionNotEqualToLength":
		return fmt.Errorf("%w: %s", errPositionMismatch, svcErr.Message)
	}
	return original
}
