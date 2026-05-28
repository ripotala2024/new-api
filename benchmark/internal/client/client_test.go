package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestChat_NonStream_Success(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "hi"}}},
			"usage": map[string]any{
				"prompt_tokens":     10,
				"completion_tokens": 20,
				"total_tokens":      30,
				"prompt_tokens_details":     map[string]int{"cached_tokens": 5},
				"completion_tokens_details": map[string]int{"reasoning_tokens": 7},
			},
		})
		w.Header().Set("Content-Type", "application/json")
		w.Write(body)
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "k", Timeout: 5 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{Model: "m", User: "hi", MaxTokens: 100})
	if res.ErrorKind != KindOK {
		t.Fatalf("kind=%s msg=%s", res.ErrorKind, res.ErrorMsg)
	}
	if res.Usage.Total != 30 || res.Usage.CacheReadTokens != 5 || res.Usage.ReasoningTokens != 7 {
		t.Errorf("usage = %+v", res.Usage)
	}
}

func TestChat_5xx_Classified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"oops"}`, 503)
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "k", Timeout: 5 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{Model: "m", User: "hi", MaxTokens: 100})
	if res.ErrorKind != Kind5xx || res.StatusCode != 503 {
		t.Errorf("got kind=%s code=%d", res.ErrorKind, res.StatusCode)
	}
}

func TestChat_429_Classified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `rate-limited`, 429)
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "k", Timeout: 5 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{Model: "m", User: "hi", MaxTokens: 100})
	if res.ErrorKind != KindRateLimit {
		t.Errorf("kind = %s", res.ErrorKind)
	}
}

func TestChat_Stream_ParsesUsageFromLastFrame(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f, _ := w.(http.Flusher)
		writeChunk := func(s string) { fmt.Fprintf(w, "data: %s\n\n", s); f.Flush() }
		writeChunk(`{"choices":[{"delta":{"content":"hello"}}]}`)
		writeChunk(`{"choices":[{"delta":{"content":" world"}}]}`)
		writeChunk(`{"choices":[{"delta":{}}],"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}}`)
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "k", Timeout: 5 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{Model: "m", User: "hi", MaxTokens: 50, Stream: true})
	if res.ErrorKind != KindOK {
		t.Fatalf("kind=%s msg=%s", res.ErrorKind, res.ErrorMsg)
	}
	if res.Usage.Prompt != 10 || res.Usage.Completion != 20 || res.Usage.Total != 30 {
		t.Errorf("usage = %+v", res.Usage)
	}
}

func TestChat_Stream_NoUsage_MarksEstimated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		f, _ := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		f.Flush()
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "k", Timeout: 5 * time.Second})
	res := c.Chat(context.Background(), ChatRequest{Model: "m", User: "hi", MaxTokens: 50, Stream: true})
	if res.ErrorKind != KindOK || !res.Estimated {
		t.Fatalf("expected ok+estimated, got kind=%s estimated=%v", res.ErrorKind, res.Estimated)
	}
}

// 回归：ctx 被主动 cancel 应分类为 KindCanceled，而不是 KindUnknown。
// 这是 start-all UI bug 的"分类失真"侧——用户取消 ≠ 未知错误。
func TestChat_ContextCanceled_ClassifiedAsCanceled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 慢响应给 client cancel 机会，但 500ms 兜底，避免 server 拖累测试时长
		select {
		case <-r.Context().Done():
		case <-time.After(500 * time.Millisecond):
		}
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL, APIKey: "k", Timeout: 10 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan Result, 1)
	go func() {
		done <- c.Chat(ctx, ChatRequest{Model: "m", User: "hi", MaxTokens: 50})
	}()
	time.Sleep(80 * time.Millisecond)
	cancel()
	select {
	case res := <-done:
		if res.ErrorKind != KindCanceled {
			t.Fatalf("ctx canceled should be KindCanceled, got %s msg=%s", res.ErrorKind, res.ErrorMsg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Chat did not return after ctx cancel")
	}
}
