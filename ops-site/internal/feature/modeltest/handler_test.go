package modeltest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRunRejectsIncompatibleModeAndProtocol(t *testing.T) {
	h := New(nil)
	body, err := json.Marshal(runReq{
		URL: "https://example.test", SK: "sk-test", Model: "gpt-image-2",
		Mode: modeImage, Protocol: protocolOpenAIChat, Prompt: "draw",
	})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	h.Run(rec, httptest.NewRequest(http.MethodPost, "/api/run", bytes.NewReader(body)))
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "模态与协议不兼容")
}

func TestRunUsesExplicitSingleModel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		_, err := w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
		require.NoError(t, err)
	}))
	defer upstream.Close()

	h := New(nil)
	body, err := json.Marshal(runReq{
		URL: upstream.URL, SK: "sk-test", Model: "custom-model",
		Mode: modeText, Protocol: protocolOpenAIChat, Prompt: "hello",
	})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	h.Run(rec, httptest.NewRequest(http.MethodPost, "/api/run", bytes.NewReader(body)))
	require.Equal(t, http.StatusOK, rec.Code)

	var out struct {
		Total   int `json:"total"`
		Passed  int `json:"passed"`
		Results []struct {
			Model string `json:"model"`
			OK    bool   `json:"ok"`
		} `json:"results"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	require.Equal(t, 1, out.Total)
	require.Equal(t, 1, out.Passed)
	require.Len(t, out.Results, 1)
	require.Equal(t, "custom-model", out.Results[0].Model)
	require.True(t, out.Results[0].OK)
}
