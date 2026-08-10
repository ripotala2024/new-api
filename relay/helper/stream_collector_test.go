package helper

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamCollector_ReassembleSimpleText(t *testing.T) {
	collector := NewStreamCollector()

	// Simulate SSE events
	collector.Append("event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_123\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-3\",\"usage\":{\"input_tokens\":10,\"output_tokens\":0}}}\n\n")
	collector.Append("event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
	collector.Append("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n")
	collector.Append("event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\" world\"}}\n\n")
	collector.Append("event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
	collector.Append("event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":5}}\n\n")
	collector.Append("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")

	result, err := collector.Reassemble()
	if err != nil {
		t.Fatalf("Reassemble failed: %v", err)
	}

	if result["id"] != "msg_123" {
		t.Errorf("Expected id 'msg_123', got '%v'", result["id"])
	}

	content, ok := result["content"].([]interface{})
	if !ok || len(content) != 1 {
		t.Fatalf("Expected content array with 1 element, got %v", result["content"])
	}

	block := content[0].(map[string]interface{})
	if block["type"] != "text" || block["text"] != "Hello world" {
		t.Errorf("Expected text block 'Hello world', got %v", block)
	}

	if result["stop_reason"] != "end_turn" {
		t.Errorf("Expected stop_reason 'end_turn', got '%v'", result["stop_reason"])
	}
}

// Reassembly used to walk indices 0..len(contentBlocks), so any block set that
// was not a dense range starting at 0 lost its tail. A thinking block followed
// by text arrives as indices 1 and 2 whenever the collector misses index 0,
// which silently dropped the assistant's actual answer from the trace.
func TestStreamCollector_KeepsBlocksWithNonZeroStartIndex(t *testing.T) {
	collector := NewStreamCollector()
	collector.Append("event: content_block_start\ndata: {\"index\":1,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n")
	collector.Append("event: content_block_delta\ndata: {\"index\":1,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"weighing\"}}\n\n")
	collector.Append("event: content_block_start\ndata: {\"index\":2,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
	collector.Append("event: content_block_delta\ndata: {\"index\":2,\"delta\":{\"type\":\"text_delta\",\"text\":\"answer\"}}\n\n")

	result, err := collector.Reassemble()
	require.NoError(t, err)

	content, ok := result["content"].([]interface{})
	require.True(t, ok, "content must be an array, got %T", result["content"])
	require.Len(t, content, 2, "both blocks must survive reassembly")

	first := content[0].(map[string]interface{})
	assert.Equal(t, "thinking", first["type"])
	assert.Equal(t, "weighing", first["thinking"])

	second := content[1].(map[string]interface{})
	assert.Equal(t, "text", second["type"])
	assert.Equal(t, "answer", second["text"])
}

// content_block_stop wrote straight into contentBlocks[idx] without checking
// that the index had a block, so an input_json_delta carrying an index the
// stream never opened panicked with "assignment to entry in nil map". The
// panic surfaced inside the relay request goroutine, not just in the trace.
func TestStreamCollector_ToolDeltaWithUnopenedIndexDoesNotPanic(t *testing.T) {
	collector := NewStreamCollector()
	collector.Append("event: content_block_start\ndata: {\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"t1\",\"name\":\"Bash\"}}\n\n")
	collector.Append("event: content_block_delta\ndata: {\"index\":5,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"a\\\":1}\"}}\n\n")
	collector.Append("event: content_block_stop\ndata: {\"index\":5}\n\n")

	result, err := collector.Reassemble()
	require.NoError(t, err)

	content, ok := result["content"].([]interface{})
	require.True(t, ok)
	require.Len(t, content, 1, "the orphan index must not create a block")
	assert.Equal(t, "tool_use", content[0].(map[string]interface{})["type"])
}

// A tool call's arguments arrive as input_json_delta fragments that only form
// valid JSON once concatenated at content_block_stop. Losing this means every
// traced tool call shows empty arguments.
func TestStreamCollector_ToolUseInputAssembledFromFragments(t *testing.T) {
	collector := NewStreamCollector()
	collector.Append("event: content_block_start\ndata: {\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"Bash\"}}\n\n")
	collector.Append("event: content_block_delta\ndata: {\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"comm\"}}\n\n")
	collector.Append("event: content_block_delta\ndata: {\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"and\\\":\\\"ls\\\"}\"}}\n\n")
	collector.Append("event: content_block_stop\ndata: {\"index\":0}\n\n")

	result, err := collector.Reassemble()
	require.NoError(t, err)

	content := result["content"].([]interface{})
	require.Len(t, content, 1)
	block := content[0].(map[string]interface{})
	assert.Equal(t, "toolu_1", block["id"])
	assert.NotContains(t, block, "_input_parse_error")

	input, ok := block["input"].(map[string]interface{})
	require.True(t, ok, "input must parse into an object, got %#v", block["input"])
	assert.Equal(t, "ls", input["command"])
}

// Truncated tool JSON (upstream cut mid-stream) must keep the raw fragments and
// flag the failure instead of dropping the arguments outright.
func TestStreamCollector_TruncatedToolInputKeepsRawAndFlags(t *testing.T) {
	collector := NewStreamCollector()
	collector.Append("event: content_block_start\ndata: {\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"toolu_2\",\"name\":\"Bash\"}}\n\n")
	collector.Append("event: content_block_delta\ndata: {\"index\":0,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"command\\\":\\\"ls\"}}\n\n")
	collector.Append("event: content_block_stop\ndata: {\"index\":0}\n\n")

	result, err := collector.Reassemble()
	require.NoError(t, err)

	block := result["content"].([]interface{})[0].(map[string]interface{})
	assert.Equal(t, true, block["_input_parse_error"])
	assert.Equal(t, "{\"command\":\"ls", block["input"])
}

// An empty or non-SSE body must reassemble to an empty content array rather
// than a JSON null, which downstream consumers treat as a missing field.
func TestStreamCollector_EmptyStreamYieldsEmptyContentArray(t *testing.T) {
	collector := NewStreamCollector()
	collector.Append("event: message_start\ndata: {\"message\":{\"id\":\"msg_x\",\"model\":\"claude-3\"}}\n\n")

	result, err := collector.Reassemble()
	require.NoError(t, err)

	content, ok := result["content"].([]interface{})
	require.True(t, ok, "content must be an array even with no blocks, got %#v", result["content"])
	assert.Empty(t, content)
}
