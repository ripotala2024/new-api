package mirror

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const backupTaskPath = apiPrefix + "/admin/backup/task"

func backupTaskHTTPFixture(t *testing.T, cfg BackupConfig) (*Server, func(context.Context, string, string, string) *httptest.ResponseRecorder) {
	t.Helper()
	m, sources := backupFixture(t)
	m.CoverageStart = 1700000000
	m.DataAsOf = m.CoverageStart + 86400
	for _, kind := range kinds {
		m.Progress[kind] = Progress{AsOf: m.DataAsOf, New: Cursor{Stamp: m.DataAsOf * specs[kind].Scale}}
	}
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	sources[1].Data = raw
	sources = append(sources,
		backupSource{ArchivePath: "MODE", Data: []byte("mirror\n")},
		backupSource{ArchivePath: "SOURCE_IDENTITY", Data: []byte(strings.Repeat("a", 64) + "\n")},
		backupSource{ArchivePath: sourceSiteFile, Data: []byte(`{"version":1,"local_site":"fixture"}`)},
	)
	root := t.TempDir()
	for _, file := range sources {
		name := filepath.Join(root, file.ArchivePath)
		require.NoError(t, os.MkdirAll(filepath.Dir(name), 0700))
		require.NoError(t, os.WriteFile(name, file.Data, 0600))
	}
	store, err := NewStore(root, 256, m.CoverageStart)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s := &Server{store: store, opt: Options{Backup: cfg}, mux: http.NewServeMux(), jobContext: ctx}
	s.routes(fstest.MapFS{})
	cookie := &http.Cookie{Name: "analytics_session", Value: s.session()}
	return s, func(ctx context.Context, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		r.AddCookie(cookie)
		r.Header.Set("X-Analytics-Action", "1")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
}

func TestBackupTaskCancelAndRetryReusesVerifiedObjects(t *testing.T) {
	// CURRENT 是第一个对象；阻塞第二个对象的首次查询，确保取消前已完成一个。
	modeDigest := hex.EncodeToString(sha256Bytes([]byte("mirror\n")))
	lookupStarted := make(chan struct{})
	releaseLookup := make(chan struct{})
	markerStarted := make(chan struct{})
	releaseMarker := make(chan struct{})
	unblockMarker := sync.OnceFunc(func() { close(releaseMarker) })
	var firstLookup, firstMarker sync.Once
	var mu sync.Mutex
	objects := map[string][]byte{}
	currentPuts, markers := 0, 0
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/"+modeDigest) {
			blocked := false
			firstLookup.Do(func() { close(lookupStarted); blocked = true })
			if blocked {
				select {
				case <-releaseLookup:
				case <-r.Context().Done():
				}
			}
		}
		if r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, ".objects.json") {
			firstMarker.Do(func() { close(markerStarted) })
			select {
			case <-releaseMarker:
			case <-r.Context().Done():
				return
			}
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			if data, ok := objects[r.URL.Path]; ok {
				_, _ = w.Write(data)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case http.MethodPut:
			data, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if strings.HasSuffix(r.URL.Path, ".objects.json") {
				markers++
			} else if string(data) == newID(1)+"\n" {
				currentPuts++
			}
			objects[r.URL.Path] = data
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer cloud.Close()
	defer close(releaseLookup)
	defer unblockMarker()
	cfg := BackupConfig{Target: "s3", S3Endpoint: cloud.URL, S3Bucket: "bucket", S3Prefix: "analytics", S3Region: "us-east-1", S3PathStyle: true, S3AccessKey: "fixture", S3SecretKey: "secret"}
	s, request := backupTaskHTTPFixture(t, cfg)
	ctx := context.Background()
	submit, disconnect := context.WithCancel(ctx)
	defer disconnect()
	w := request(submit, http.MethodPost, backupTaskPath, `{"format":"objects"}`)
	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
	var started struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &started))
	require.NotEmpty(t, started.ID)
	disconnect()
	select {
	case <-lookupStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("备份没有在提交连接断开后继续处理对象")
	}

	readTask := func(check assert.TestingT) map[string]any {
		w := request(ctx, http.MethodGet, backupTaskPath, "")
		var view struct {
			Task map[string]any `json:"task"`
		}
		assert.Equal(check, http.StatusOK, w.Code, w.Body.String())
		assert.NoError(check, json.Unmarshal(w.Body.Bytes(), &view))
		return view.Task
	}
	task := readTask(t)
	assert.Equal(t, started.ID, task["id"])
	assert.Equal(t, s.store.Current().ID, task["snapshot_id"])
	assert.Equal(t, "running", task["state"])
	assert.Equal(t, "checking_objects", task["phase"])
	assert.Positive(t, task["started"])
	assert.EqualValues(t, 6, task["total_files"])
	assert.EqualValues(t, 1, task["processed_files"])
	assert.EqualValues(t, 1, task["uploaded_files"])
	assert.EqualValues(t, 5, task["remaining_files"])
	assert.EqualValues(t, 5, task["unclassified_files"])

	w = request(ctx, http.MethodPost, backupTaskPath, `{"format":"objects"}`)
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), started.ID)
	w = request(ctx, http.MethodPost, apiPrefix+"/admin/backup/verify", "not-an-archive")
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "BACKUP_BUSY")
	w = request(ctx, http.MethodPost, backupTaskPath+"/"+started.ID+"/cancel", "{}")
	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"state":"canceling"`)
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, "canceled", readTask(c)["state"])
	}, 5*time.Second, 10*time.Millisecond)
	assert.Empty(t, s.store.BackupRecords())
	mu.Lock()
	assert.Equal(t, 0, markers)
	assert.Equal(t, 1, currentPuts)
	mu.Unlock()

	w = request(ctx, http.MethodPost, backupTaskPath+"/"+started.ID+"/retry", "{}")
	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
	select {
	case <-markerStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("重试未进入发布阶段")
	}
	task = readTask(t)
	retryID, ok := task["id"].(string)
	require.True(t, ok)
	assert.Equal(t, "running", task["state"])
	assert.Equal(t, "publishing", task["phase"])
	assert.EqualValues(t, 6, task["processed_files"])
	assert.Empty(t, s.store.BackupRecords())
	w = request(ctx, http.MethodPost, backupTaskPath+"/"+retryID+"/cancel", "{}")
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "BACKUP_TASK_PUBLISHING")
	unblockMarker()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, "success", readTask(c)["state"])
	}, 5*time.Second, 10*time.Millisecond)
	task = readTask(t)
	assert.NotEqual(t, started.ID, task["id"])
	assert.Equal(t, s.store.Current().ID, task["snapshot_id"])
	assert.EqualValues(t, 6, task["processed_files"])
	assert.EqualValues(t, 5, task["uploaded_files"])
	assert.EqualValues(t, 1, task["reused_files"])
	assert.Zero(t, task["remaining_files"])
	require.Len(t, s.store.BackupRecords(), 1)
	mu.Lock()
	assert.Equal(t, 1, markers)
	assert.Equal(t, 1, currentPuts)
	mu.Unlock()

	w = request(ctx, http.MethodPost, apiPrefix+"/admin/backup", `{"format":"objects"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var legacy BackupRecord
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &legacy))
	assert.NotEmpty(t, legacy.BackupID)
	assert.Equal(t, s.store.Current().ID, legacy.SnapshotID)
	assert.Zero(t, legacy.UploadedBytes)
	assert.Equal(t, legacy.Bytes, legacy.ReusedBytes)
	assert.Equal(t, retryID, readTask(t)["id"])
}

func TestBackupTaskShowsStreamingVerificationOccupant(t *testing.T) {
	s, request := backupTaskHTTPFixture(t, BackupConfig{Target: "local"})
	ctx := context.Background()
	body, writer := io.Pipe()
	defer writer.Close()
	defer body.Close()
	r := httptest.NewRequest(http.MethodPost, apiPrefix+"/admin/backup/verify", body)
	r.AddCookie(&http.Cookie{Name: "analytics_session", Value: s.session()})
	r.Header.Set("X-Analytics-Action", "1")
	done := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		done <- w.Code
	}()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		w := request(ctx, http.MethodGet, backupTaskPath, "")
		assert.Equal(c, http.StatusOK, w.Code)
		assert.Contains(c, w.Body.String(), `"kind":"backup_verify"`)
	}, 5*time.Second, 10*time.Millisecond)
	w := request(ctx, http.MethodPost, backupTaskPath, `{}`)
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), `"kind":"backup_verify"`)
	require.NoError(t, writer.Close())
	select {
	case status := <-done:
		assert.Equal(t, http.StatusUnprocessableEntity, status)
	case <-time.After(5 * time.Second):
		t.Fatal("归档校验未结束")
	}
	w = request(ctx, http.MethodGet, backupTaskPath, "")
	assert.JSONEq(t, `{"active":null,"task":null}`, w.Body.String())
}

func TestBackupTaskFailureAndStaleRetry(t *testing.T) {
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "不应出现在管理 API 响应中的夹具内容", http.StatusForbidden)
	}))
	defer cloud.Close()
	cfg := BackupConfig{Target: "s3", S3Endpoint: cloud.URL, S3Bucket: "bucket", S3Prefix: "analytics", S3Region: "us-east-1", S3PathStyle: true, S3AccessKey: "fixture", S3SecretKey: "secret"}
	s, request := backupTaskHTTPFixture(t, cfg)
	ctx := context.Background()
	w := request(ctx, http.MethodPost, backupTaskPath, `{"format":"objects"}`)
	require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
	var task struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &task))
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		w := request(ctx, http.MethodGet, backupTaskPath, "")
		assert.Equal(c, http.StatusOK, w.Code)
		assert.Contains(c, w.Body.String(), `"state":"failed"`)
		assert.Contains(c, w.Body.String(), `"phase":"checking_objects"`)
		assert.Contains(c, w.Body.String(), `"error":"BACKUP_OBJECT_LOOKUP_FAILED"`)
		assert.NotContains(c, w.Body.String(), "不应出现在")
	}, 5*time.Second, 10*time.Millisecond)
	assert.Empty(t, s.store.BackupRecords())

	// 模拟普通同步在失败后发布了另一个完整快照；重试不能切换到它。
	s.store.mu.Lock()
	s.store.active.ID = newID(2)
	s.store.mu.Unlock()
	w = request(ctx, http.MethodPost, backupTaskPath+"/"+task.ID+"/retry", "{}")
	assert.Equal(t, http.StatusConflict, w.Code)
	assert.Contains(t, w.Body.String(), "BACKUP_SNAPSHOT_CHANGED")
	w = request(ctx, http.MethodGet, backupTaskPath, "")
	assert.Contains(t, w.Body.String(), task.ID)
	assert.Contains(t, w.Body.String(), `"active":null`)
}

func TestBackupTaskAuthRequiresAdminAndActionHeader(t *testing.T) {
	s := &Server{opt: Options{Mode: "mirror"}, mux: http.NewServeMux()}
	s.routes(fstest.MapFS{})
	embedded := newTestEmbedHeaders(t, s)
	admin := &http.Cookie{Name: "analytics_session", Value: s.session()}
	for _, tc := range []struct {
		name, method, path string
		cookie             *http.Cookie
		embedded           bool
		action             bool
		want               int
	}{
		{"未登录查询", http.MethodGet, backupTaskPath, nil, false, false, http.StatusUnauthorized},
		{"嵌入页查询", http.MethodGet, backupTaskPath, nil, true, false, http.StatusForbidden},
		{"嵌入页提交", http.MethodPost, backupTaskPath, nil, true, true, http.StatusForbidden},
		{"嵌入页混合管理员 Cookie", http.MethodGet, backupTaskPath, admin, true, false, http.StatusForbidden},
		{"提交缺少操作头", http.MethodPost, backupTaskPath, admin, false, false, http.StatusForbidden},
		{"取消缺少操作头", http.MethodPost, backupTaskPath + "/old/cancel", admin, false, false, http.StatusForbidden},
		{"重试未登录", http.MethodPost, backupTaskPath + "/old/retry", nil, false, true, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
			if tc.embedded {
				r.Header = embedded.Clone()
			}
			if tc.cookie != nil {
				r.AddCookie(tc.cookie)
			}
			if tc.action {
				r.Header.Set("X-Analytics-Action", "1")
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			assert.Equal(t, tc.want, w.Code, w.Body.String())
			if tc.embedded {
				assert.Contains(t, w.Body.String(), "EMBED_READ_ONLY")
			}
		})
	}
}
