package dto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiChatRequest_ExtractUserTexts(t *testing.T) {
	t.Parallel()

	t.Run("empty", func(t *testing.T) {
		r := &GeminiChatRequest{}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("skip non-user role", func(t *testing.T) {
		r := &GeminiChatRequest{Contents: []GeminiChatContent{
			{Role: "model", Parts: []GeminiPart{{Text: "hi"}}},
		}}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("user with multiple parts merges text", func(t *testing.T) {
		r := &GeminiChatRequest{Contents: []GeminiChatContent{
			{Role: "user", Parts: []GeminiPart{
				{Text: "hello "},
				{Text: "who are you"},
			}},
		}}
		require.Equal(t, []string{"hello who are you"}, r.ExtractUserTexts())
	})

	t.Run("first and last", func(t *testing.T) {
		r := &GeminiChatRequest{Contents: []GeminiChatContent{
			{Role: "user", Parts: []GeminiPart{{Text: "first"}}},
			{Role: "model", Parts: []GeminiPart{{Text: "hi"}}},
			{Role: "user", Parts: []GeminiPart{{Text: "last"}}},
		}}
		require.Equal(t, []string{"first", "last"}, r.ExtractUserTexts())
	})

	t.Run("no text parts yields empty", func(t *testing.T) {
		r := &GeminiChatRequest{Contents: []GeminiChatContent{
			{Role: "user", Parts: []GeminiPart{}},
		}}
		require.Nil(t, r.ExtractUserTexts())
	})
}
