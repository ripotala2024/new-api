package dto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClaudeRequest_ExtractUserTexts(t *testing.T) {
	t.Parallel()

	t.Run("empty", func(t *testing.T) {
		r := &ClaudeRequest{}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("single string content", func(t *testing.T) {
		r := &ClaudeRequest{Messages: []ClaudeMessage{
			{Role: "user", Content: "who are you"},
		}}
		require.Equal(t, []string{"who are you"}, r.ExtractUserTexts())
	})

	t.Run("skip assistant", func(t *testing.T) {
		r := &ClaudeRequest{Messages: []ClaudeMessage{
			{Role: "assistant", Content: "hi"},
		}}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("multimodal user takes only text blocks", func(t *testing.T) {
		r := &ClaudeRequest{Messages: []ClaudeMessage{
			{Role: "user", Content: []any{
				map[string]any{"type": "text", "text": "你是谁"},
				map[string]any{"type": "image", "source": map[string]any{}},
			}},
		}}
		require.Equal(t, []string{"你是谁"}, r.ExtractUserTexts())
	})

	t.Run("first and last", func(t *testing.T) {
		r := &ClaudeRequest{Messages: []ClaudeMessage{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "last"},
		}}
		require.Equal(t, []string{"first", "last"}, r.ExtractUserTexts())
	})
}
