package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubLocker 按预设结果响应，用于驱动锁竞争路径。
type stubLocker struct {
	grant     bool
	lockCalls int
	released  int
}

func (s *stubLocker) Lock(_ context.Context, _ string) (func(), bool) {
	s.lockCalls++
	if !s.grant {
		return func() {}, false
	}
	return func() { s.released++ }, true
}

// testSessionCreatedAt 是测试用的固定会话创建时间，落在 2026 年 8 月。
var testSessionCreatedAt = time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)

func testRecords(sessionID string, flowIDs ...string) []*common.TraceRecord {
	records := make([]*common.TraceRecord, 0, len(flowIDs))
	for _, id := range flowIDs {
		records = append(records, &common.TraceRecord{
			TokenID:   7,
			TokenName: "test-token",
			SessionID: sessionID,
			FlowID:    id,
			Duration:  1.5,
			Status:    200,
			Timestamp: testSessionCreatedAt,
			Request:   map[string]interface{}{"model": "claude-opus-4-8"},
			Response:  map[string]interface{}{"id": "msg-" + id},
		})
	}
	return records
}

func TestBuildSessionObjectKey_OneFilePerSession(t *testing.T) {
	key := buildSessionObjectKey(7, "test-token", testSessionCreatedAt, "866083c0-5036-4967-bf09-ddde403d2713")

	assert.Equal(t, "traces/test-token_7/202608/15/session_866083c0-5036-4967-bf09-ddde403d2713.jsonl", key)
	assert.Equal(t, key, buildSessionObjectKey(7, "test-token", testSessionCreatedAt, "866083c0-5036-4967-bf09-ddde403d2713"),
		"同一会话必须始终解析到同一个对象")
}

func TestBuildSessionObjectKey_EmptySessionFallsBackToUnknown(t *testing.T) {
	// 丢数据比路径难看更糟：session_id 缺失时仍要落盘。
	assert.Equal(t, "traces/test-token_7/202608/15/session_unknown.jsonl",
		buildSessionObjectKey(7, "test-token", testSessionCreatedAt, ""))
}

func TestUpload_TwoBatchesLandInOneObjectAsSeparateLines(t *testing.T) {
	store := newFakeObjectStore()
	locker := &stubLocker{grant: true}
	uploader := NewUploader(store, locker, "pod-a")
	ctx := context.Background()

	require.NoError(t, uploader.Upload(ctx, 7, "test-token", testSessionCreatedAt, "sess-a", testRecords("sess-a", "f1")))
	require.NoError(t, uploader.Upload(ctx, 7, "test-token", testSessionCreatedAt, "sess-a", testRecords("sess-a", "f2", "f3")))

	require.Len(t, store.objects, 1, "两批记录必须落进同一个对象")
	content := string(store.objects["traces/test-token_7/202608/15/session_sess-a.jsonl"])
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")

	require.Len(t, lines, 3, "三条记录应为三行")
	assert.Contains(t, lines[0], `"flow_id":"f1"`)
	assert.Contains(t, lines[1], `"flow_id":"f2"`)
	assert.Contains(t, lines[2], `"flow_id":"f3"`)
	assert.True(t, strings.HasSuffix(content, "\n"), "每行必须以换行结尾，否则下批追加会粘行")
}

func TestUpload_RecordRetainsMetadataFields(t *testing.T) {
	store := newFakeObjectStore()
	uploader := NewUploader(store, &stubLocker{grant: true}, "pod-a")

	require.NoError(t, uploader.Upload(context.Background(), 7, "test-token", testSessionCreatedAt, "sess-a", testRecords("sess-a", "f1")))

	line := string(store.objects["traces/test-token_7/202608/15/session_sess-a.jsonl"])
	// 查询侧的过滤/排序/去重依赖这些字段，裁掉它们会让 trace_query 失效。
	assert.Contains(t, line, `"token_id":7`)
	assert.Contains(t, line, `"session_id":"sess-a"`)
	assert.Contains(t, line, `"status":200`)
	assert.Contains(t, line, `"timestamp":`)
}

func TestUpload_LockedSessionIsSkippedWithoutWriting(t *testing.T) {
	store := newFakeObjectStore()
	locker := &stubLocker{grant: false}
	uploader := NewUploader(store, locker, "pod-a")

	err := uploader.Upload(context.Background(), 7, "test-token", testSessionCreatedAt, "sess-a", testRecords("sess-a", "f1"))

	require.ErrorIs(t, err, errSessionLocked,
		"锁被占时必须返回 errSessionLocked，调用方据此跳过 ack")
	assert.Empty(t, store.objects, "拿不到锁时不得写入")
	assert.Equal(t, 0, store.appendCall, "拿不到锁时不得调用 Append")
}

func TestUpload_ReleasesLockAfterSuccess(t *testing.T) {
	locker := &stubLocker{grant: true}
	uploader := NewUploader(newFakeObjectStore(), locker, "pod-a")

	require.NoError(t, uploader.Upload(context.Background(), 7, "test-token", testSessionCreatedAt, "sess-a", testRecords("sess-a", "f1")))

	assert.Equal(t, 1, locker.released, "成功后必须释放锁，否则该会话会被自己阻塞到 TTL")
}

func TestUpload_PositionMismatchIsRetriedAfterRefetch(t *testing.T) {
	store := newFakeObjectStore()
	// 第一次 Append 模拟位置过期，第二次正常写入。
	store.appendErrs = []error{errPositionMismatch}
	uploader := NewUploader(store, &stubLocker{grant: true}, "pod-a")

	err := uploader.Upload(context.Background(), 7, "test-token", testSessionCreatedAt, "sess-a", testRecords("sess-a", "f1"))

	require.NoError(t, err, "位置冲突必须重取位置后重试成功，而不是丢弃本批")
	assert.Equal(t, 2, store.appendCall, "应恰好重试一次")
	assert.Equal(t, 2, store.sizeCalls, "重试前必须重新查询位置")
	assert.Contains(t, string(store.objects["traces/test-token_7/202608/15/session_sess-a.jsonl"]), `"flow_id":"f1"`)
}

func TestUpload_PersistentPositionMismatchFailsWithoutLosingRecords(t *testing.T) {
	store := newFakeObjectStore()
	store.appendErrs = []error{errPositionMismatch, errPositionMismatch, errPositionMismatch}
	uploader := NewUploader(store, &stubLocker{grant: true}, "pod-a")

	err := uploader.Upload(context.Background(), 7, "test-token", testSessionCreatedAt, "sess-a", testRecords("sess-a", "f1"))

	// 返回错误让调用方保留 processing list 中的记录，下次启动恢复。
	require.Error(t, err)
	assert.Equal(t, 3, store.appendCall, "重试上限为 3 次")
}

func TestUpload_EmptyRecordsIsNoOp(t *testing.T) {
	store := newFakeObjectStore()
	locker := &stubLocker{grant: true}
	uploader := NewUploader(store, locker, "pod-a")

	require.NoError(t, uploader.Upload(context.Background(), 7, "test-token", testSessionCreatedAt, "sess-a", nil))

	assert.Equal(t, 0, locker.lockCalls, "空批次不该去抢锁")
	assert.Empty(t, store.objects)
}
