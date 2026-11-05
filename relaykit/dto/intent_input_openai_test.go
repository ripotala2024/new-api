package dto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeneralOpenAIRequest_ExtractUserTexts(t *testing.T) {
	t.Parallel()

	t.Run("empty messages", func(t *testing.T) {
		r := &GeneralOpenAIRequest{}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("skip non-user roles", func(t *testing.T) {
		r := &GeneralOpenAIRequest{Messages: []Message{
			{Role: "system", Content: "sys"},
			{Role: "assistant", Content: "hi"},
		}}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("single user plain text", func(t *testing.T) {
		r := &GeneralOpenAIRequest{Messages: []Message{
			{Role: "user", Content: "你是谁"},
		}}
		require.Equal(t, []string{"你是谁"}, r.ExtractUserTexts())
	})

	t.Run("multi turn keeps first and last", func(t *testing.T) {
		r := &GeneralOpenAIRequest{Messages: []Message{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "second"},
			{Role: "assistant", Content: "done"},
			{Role: "user", Content: "third"},
		}}
		require.Equal(t, []string{"first", "third"}, r.ExtractUserTexts())
	})

	t.Run("empty content skipped", func(t *testing.T) {
		r := &GeneralOpenAIRequest{Messages: []Message{
			{Role: "user", Content: ""},
			{Role: "user", Content: "real"},
		}}
		require.Equal(t, []string{"real"}, r.ExtractUserTexts())
	})
}
