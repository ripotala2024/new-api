package dto

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIResponsesRequest_ExtractUserTexts(t *testing.T) {
	t.Parallel()

	t.Run("nil input", func(t *testing.T) {
		r := &OpenAIResponsesRequest{}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("input is plain string", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`"who are you"`)}
		require.Equal(t, []string{"who are you"}, r.ExtractUserTexts())
	})

	t.Run("input is array with user text role", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`[
			{"role":"user","content":"你是谁"}
		]`)}
		require.Equal(t, []string{"你是谁"}, r.ExtractUserTexts())
	})

	t.Run("skip non-user role", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`[
			{"role":"system","content":"sys"},
			{"role":"assistant","content":"hi"}
		]`)}
		require.Nil(t, r.ExtractUserTexts())
	})

	t.Run("user multimodal content array picks text", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`[
			{"role":"user","content":[
				{"type":"input_text","text":"hello "},
				{"type":"input_image","image_url":"http://x"},
				{"type":"input_text","text":"who are you"}
			]}
		]`)}
		require.Equal(t, []string{"hello who are you"}, r.ExtractUserTexts())
	})

	t.Run("first and last", func(t *testing.T) {
		r := &OpenAIResponsesRequest{Input: json.RawMessage(`[
			{"role":"user","content":"first"},
			{"role":"assistant","content":"ok"},
			{"role":"user","content":"last"}
		]`)}
		require.Equal(t, []string{"first", "last"}, r.ExtractUserTexts())
	})
}
