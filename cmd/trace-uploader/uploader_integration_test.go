package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 本文件从写入侧验证新路径格式的端到端行为：真实 Uploader + 内存对象存储，
// 确认落盘的对象键、目录分层与文件内容都符合查询侧的预期。
//
// 查询侧对应的链路测试在 controller/trace_query_integration_test.go。
// 两侧共用 common.TraceSessionObjectKey 作为唯一真相源，因此各自锁住
// 自己那一半即可覆盖完整契约。

// TestIntegration_UploadProducesQueryableKey 确认上传落盘的键
// 与查询侧前缀构造出的路径一致，且内容可按 JSONL 逐行解析。
func TestIntegration_UploadProducesQueryableKey(t *testing.T) {
	store := newFakeObjectStore()
	uploader := NewUploader(store, &stubLocker{grant: true}, "inst-1")

	records := testRecords("sess-abc", "flow-1", "flow-2")
	require.NoError(t, uploader.Upload(
		context.Background(), 7, "test-token", testSessionCreatedAt, "sess-abc", records))

	// 落盘的键必须唯一，且等于 common 真相源的产出。
	require.Len(t, store.objects, 1, "一个会话应只产出一个对象")

	wantKey := common.TraceSessionObjectKey(7, "test-token", testSessionCreatedAt, "sess-abc")
	data, ok := store.objects[wantKey]
	require.True(t, ok, "落盘键与真相源不一致，实际键: %v", keysOf(store.objects))

	// 键必须落在 token 级前缀下 —— 这是查询侧 ListObjects 能找到它的前提。
	prefix := common.TraceTokenObjectPrefix(7, "test-token")
	assert.True(t, strings.HasPrefix(wantKey, prefix),
		"键 %q 不在查询侧前缀 %q 之下", wantKey, prefix)

	// 内容是每记录一行的 JSONL，查询侧 scanTraceJSONL 依赖这一点。
	lines := splitJSONLines(t, data)
	require.Len(t, lines, 2, "两条记录应产出两行")
	assert.Equal(t, "flow-1", lines[0]["flow_id"])
	assert.Equal(t, "flow-2", lines[1]["flow_id"])
}

// TestIntegration_MonthlyPartitioning 确认分月目录真的按会话创建时间分层，
// 不同月份的会话落在不同目录，同月份的落在同一目录。
func TestIntegration_MonthlyPartitioning(t *testing.T) {
	store := newFakeObjectStore()
	uploader := NewUploader(store, &stubLocker{grant: true}, "inst-1")

	cases := []struct {
		sessionID string
		createdAt time.Time
		wantMonth string
	}{
		{"sess-jun", time.Date(2026, 6, 30, 23, 59, 59, 0, time.UTC), "202606"},
		{"sess-jul", time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), "202607"},
		{"sess-jul-2", time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC), "202607"},
		{"sess-jan", time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), "202701"},
	}

	for _, tc := range cases {
		require.NoError(t, uploader.Upload(
			context.Background(), 7, "test-token", tc.createdAt, tc.sessionID,
			testRecords(tc.sessionID, "flow-x")))
	}

	require.Len(t, store.objects, 4, "四个会话应产出四个对象")

	for _, tc := range cases {
		key := common.TraceSessionObjectKey(7, "test-token", tc.createdAt, tc.sessionID)
		require.Contains(t, store.objects, key)
		assert.Contains(t, key, "/"+tc.wantMonth+"/",
			"会话 %s 应落在 %s 月目录，实际键 %q", tc.sessionID, tc.wantMonth, key)
	}

	// 同月两个会话必须共享目录前缀，跨月的不共享。
	julPrefix := fmt.Sprintf("%s202607/", common.TraceTokenObjectPrefix(7, "test-token"))
	julCount := 0
	for key := range store.objects {
		if strings.HasPrefix(key, julPrefix) {
			julCount++
		}
	}
	assert.Equal(t, 2, julCount, "七月目录下应有两个会话")
}

// TestIntegration_MultipleBatchesAppendToSameObject 确认同一会话分多批上传时
// 追加到同一对象而非产生多个文件 —— 查询侧按会话去重依赖这个不变量。
func TestIntegration_MultipleBatchesAppendToSameObject(t *testing.T) {
	store := newFakeObjectStore()
	uploader := NewUploader(store, &stubLocker{grant: true}, "inst-1")

	for _, flowID := range []string{"flow-1", "flow-2", "flow-3"} {
		require.NoError(t, uploader.Upload(
			context.Background(), 7, "test-token", testSessionCreatedAt, "sess-abc",
			testRecords("sess-abc", flowID)))
	}

	require.Len(t, store.objects, 1, "三批上传应追加到同一对象")

	key := common.TraceSessionObjectKey(7, "test-token", testSessionCreatedAt, "sess-abc")
	lines := splitJSONLines(t, store.objects[key])
	require.Len(t, lines, 3, "三批各一条记录应产出三行")
	assert.Equal(t, "flow-1", lines[0]["flow_id"])
	assert.Equal(t, "flow-3", lines[2]["flow_id"])
}

// TestIntegration_TokenNameSanitizedInPath 确认含特殊字符的令牌名称
// 落盘后仍是合法单层目录，不会因为斜杠等字符撑出额外层级
// （多出一层会让查询侧的 parseTraceObjectKey 解析失败）。
func TestIntegration_TokenNameSanitizedInPath(t *testing.T) {
	cases := []struct {
		name      string
		tokenName string
	}{
		{"含斜杠", "team/prod"},
		{"含空格", "my key"},
		{"含冒号", "env:prod"},
		{"含反斜杠", "win\\path"},
		{"含问号井号", "what?#now"},
		{"空名称", ""},
		{"仅空格", "   "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeObjectStore()
			uploader := NewUploader(store, &stubLocker{grant: true}, "inst-1")

			require.NoError(t, uploader.Upload(
				context.Background(), 7, tc.tokenName, testSessionCreatedAt, "sess-abc",
				testRecords("sess-abc", "flow-1")))

			require.Len(t, store.objects, 1)
			key := keysOf(store.objects)[0]

			// traces/{name}_{id}/{YYYYMM}/session_{sid}.jsonl 恰好 4 段。
			segments := strings.Split(key, "/")
			assert.Len(t, segments, 4,
				"令牌名 %q 未被转义成单层目录，键: %q", tc.tokenName, key)
			assert.Equal(t, "traces", segments[0])
			assert.True(t, strings.HasSuffix(segments[1], "_7"),
				"第二段应以 _7 结尾，实际 %q", segments[1])
		})
	}
}

// TestIntegration_LockedSessionWritesNothing 确认锁竞争时不产生半成品对象：
// 另一实例持锁期间本实例必须完全不写，否则会出现内容重复。
func TestIntegration_LockedSessionWritesNothing(t *testing.T) {
	store := newFakeObjectStore()
	uploader := NewUploader(store, &stubLocker{grant: false}, "inst-2")

	err := uploader.Upload(
		context.Background(), 7, "test-token", testSessionCreatedAt, "sess-abc",
		testRecords("sess-abc", "flow-1"))

	require.ErrorIs(t, err, errSessionLocked)
	assert.Empty(t, store.objects, "拿不到锁时不应写入任何对象")
}

// splitJSONLines 把落盘字节按行解析成 JSON 对象，模拟查询侧的 scanTraceJSONL。
func splitJSONLines(t *testing.T, data []byte) []map[string]interface{} {
	t.Helper()

	out := make([]map[string]interface{}, 0)
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(line), &rec),
			"落盘内容必须是合法 JSONL，出错行: %s", line)
		out = append(out, rec)
	}
	require.NoError(t, scanner.Err())
	return out
}

func keysOf(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
