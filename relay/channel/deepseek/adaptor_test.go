package deepseek

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/dto"
)

func TestConvertOpenAIRequestEnsuresToolCallReasoningContent(t *testing.T) {
	toolCalls := json.RawMessage(`[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{}"}}]`)
	keptReasoning := "The tool should be called first."

	tests := []struct {
		name     string
		messages []dto.Message
		want     []string
	}{
		{
			name:     "missing reasoning content is backfilled",
			messages: []dto.Message{{Role: "assistant", ToolCalls: toolCalls}},
			want:     []string{""},
		},
		{
			name:     "existing reasoning content is preserved",
			messages: []dto.Message{{Role: "assistant", ReasoningContent: &keptReasoning, ToolCalls: toolCalls}},
			want:     []string{keptReasoning},
		},
		{
			name:     "assistant without tool calls is unchanged",
			messages: []dto.Message{{Role: "assistant"}},
			want:     []string{"<unset>"},
		},
		{
			name:     "user and tool messages are unchanged",
			messages: []dto.Message{{Role: "user"}, {Role: "tool"}},
			want:     []string{"<unset>", "<unset>"},
		},
		{
			name: "only tool-call assistant messages are backfilled",
			messages: []dto.Message{
				{Role: "user"},
				{Role: "assistant", ToolCalls: toolCalls},
				{Role: "tool"},
				{Role: "assistant", ReasoningContent: &keptReasoning},
			},
			want: []string{"<unset>", "", "<unset>", keptReasoning},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request := &dto.GeneralOpenAIRequest{Messages: tt.messages}
			if _, err := (&Adaptor{}).ConvertOpenAIRequest(nil, nil, request); err != nil {
				t.Fatalf("ConvertOpenAIRequest returned error: %v", err)
			}
			if len(request.Messages) != len(tt.want) {
				t.Fatalf("got %d messages, want %d", len(request.Messages), len(tt.want))
			}
			for i, want := range tt.want {
				got := request.Messages[i].ReasoningContent
				if want == "<unset>" {
					if got != nil {
						t.Fatalf("message %d unexpectedly got reasoning_content %q", i, *got)
					}
					continue
				}
				if got == nil {
					t.Fatalf("message %d is missing reasoning_content", i)
				}
				if *got != want {
					t.Errorf("message %d got reasoning_content %q, want %q", i, *got, want)
				}
			}
		})
	}
}
