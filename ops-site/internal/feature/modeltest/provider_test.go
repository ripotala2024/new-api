package modeltest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIChat(t *testing.T) {
	var gotAuth, gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"42"}}]}`))
	}))
	defer srv.Close()

	res := runOne(context.Background(), TestRequest{
		URL: srv.URL + "/v1", SK: "sk-OAI", Model: "gpt-5.5", Prompt: "q"})
	if !res.OK {
		t.Fatalf("OK=false err=%s", res.Err)
	}
	if res.Content != "42" {
		t.Errorf("content=%q, want 42", res.Content)
	}
	if gotAuth != "Bearer sk-OAI" {
		t.Errorf("auth=%q", gotAuth)
	}
	if gotPath != "/v1/chat/completions" {
		t.Errorf("path=%q, want /v1/chat/completions", gotPath)
	}
	if gotBody["model"] != "gpt-5.5" {
		t.Errorf("body model=%v", gotBody["model"])
	}
	if res.LatencyMs < 0 {
		t.Errorf("latency=%d", res.LatencyMs)
	}
}

func TestOpenAIChatAddsV1ForRootURL(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, err := w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
		require.NoError(t, err)
	}))
	defer srv.Close()

	res := runOne(context.Background(), TestRequest{
		URL: srv.URL, SK: "sk", Model: "custom-model", Protocol: protocolOpenAIChat, Prompt: "q",
	})
	require.True(t, res.OK, res.Err)
	require.Equal(t, "/v1/chat/completions", gotPath)
}

func TestOpenAIResponsesPreservesV1URL(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, err := w.Write([]byte(`{"output_text":"ok"}`))
		require.NoError(t, err)
	}))
	defer srv.Close()

	res := runOne(context.Background(), TestRequest{
		URL: srv.URL + "/v1", SK: "sk", Model: "gpt-6.1-sol", Protocol: protocolOpenAIResponses, Prompt: "q",
	})
	require.True(t, res.OK, res.Err)
	require.Equal(t, "/v1/responses", gotPath)
}

func TestClaudeMessages(t *testing.T) {
	var gotKey, gotVer, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		gotVer = r.Header.Get("anthropic-version")
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"hello"},{"type":"text","text":" world"}]}`))
	}))
	defer srv.Close()

	res := runOne(context.Background(), TestRequest{
		URL: srv.URL + "/v1", SK: "sk-CLA", Model: "claude-opus-4-8", Prompt: "q"})
	if !res.OK {
		t.Fatalf("OK=false err=%s", res.Err)
	}
	if res.Content != "hello world" {
		t.Errorf("content=%q, want 'hello world'", res.Content)
	}
	if gotKey != "sk-CLA" || gotVer != "2023-06-01" {
		t.Errorf("key=%q ver=%q", gotKey, gotVer)
	}
	if gotPath != "/v1/messages" {
		t.Errorf("path=%q, want /v1/messages (去重 /v1)", gotPath)
	}
}

func TestGemini(t *testing.T) {
	var gotPath, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("key")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"gem"}]}}]}`))
	}))
	defer srv.Close()

	res := runOne(context.Background(), TestRequest{
		URL: srv.URL, SK: "sk-GEM", Model: "gemini-3.1-pro", Prompt: "q"})
	if !res.OK {
		t.Fatalf("OK=false err=%s", res.Err)
	}
	if res.Content != "gem" {
		t.Errorf("content=%q", res.Content)
	}
	if !strings.Contains(gotPath, "generateContent") {
		t.Errorf("path=%q, want generateContent", gotPath)
	}
	if gotQuery != "sk-GEM" {
		t.Errorf("key query=%q", gotQuery)
	}
}

func TestOpenAIResponses(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"output_text":"resp"}`))
	}))
	defer srv.Close()
	res := runOne(context.Background(), TestRequest{URL: srv.URL + "/v1", SK: "sk", Model: "gpt-6", Protocol: protocolOpenAIResponses, Prompt: "q"})
	if !res.OK || res.Content != "resp" || gotPath != "/v1/responses" {
		t.Fatalf("res=%+v path=%s", res, gotPath)
	}
}

func TestGeminiImage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"abc"}}]}}]}`))
	}))
	defer srv.Close()
	res := runOne(context.Background(), TestRequest{URL: srv.URL, SK: "sk", Model: "gemini-image", Mode: modeImage, Protocol: protocolGeminiImage, Prompt: "draw"})
	if !res.OK || res.ImageURL != "data:image/png;base64,abc" {
		t.Fatalf("res=%+v", res)
	}
}

func TestMiniMaxImage(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"data":[{"url":"https://img/m.png"}]}`))
	}))
	defer srv.Close()
	res := runOne(context.Background(), TestRequest{URL: srv.URL + "/v1", SK: "sk", Model: "MiniMax-H3-Image", Mode: modeImage, Protocol: protocolMiniMaxImage, Prompt: "draw"})
	if !res.OK || gotPath != "/v1/images/generations" || res.ImageURL != "https://img/m.png" {
		t.Fatalf("res=%+v path=%s", res, gotPath)
	}
}

func TestImageGen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "images/generations") {
			t.Errorf("path=%q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"url":"https://img/x.png"}]}`))
	}))
	defer srv.Close()

	res := runOne(context.Background(), TestRequest{
		URL: srv.URL + "/v1", SK: "sk-IMG", Model: "gpt-image-2", Prompt: "draw"})
	if !res.OK {
		t.Fatalf("OK=false err=%s", res.Err)
	}
	if res.ImageURL != "https://img/x.png" {
		t.Errorf("image_url=%q", res.ImageURL)
	}
}

func TestProviderError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid key"}`))
	}))
	defer srv.Close()

	res := runOne(context.Background(), TestRequest{
		URL: srv.URL + "/v1", SK: "bad", Model: "gpt-5.5", Prompt: "q"})
	if res.OK {
		t.Errorf("OK should be false on 401")
	}
	if res.Err == "" {
		t.Errorf("Err should be set")
	}
}

func TestIQVerdict(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"答案是 351 哦"}}]}`))
	}))
	defer srv.Close()

	res := runOne(context.Background(), TestRequest{
		URL: srv.URL + "/v1", SK: "sk", Model: "gpt-5.5", Prompt: "27*13", Answer: "351"})
	if res.Verdict != "pass" {
		t.Errorf("verdict=%q, want pass", res.Verdict)
	}

	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"我不知道"}}]}`))
	}))
	defer srv2.Close()
	res2 := runOne(context.Background(), TestRequest{
		URL: srv2.URL + "/v1", SK: "sk", Model: "gpt-5.5", Prompt: "27*13", Answer: "351"})
	if res2.Verdict != "fail" {
		t.Errorf("verdict=%q, want fail", res2.Verdict)
	}
}
