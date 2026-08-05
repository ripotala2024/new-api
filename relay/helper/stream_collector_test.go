package helper

import (
	"testing"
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
