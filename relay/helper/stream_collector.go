package helper

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"
)

// StreamCollector collects SSE chunks and reassembles them into a complete response
type StreamCollector struct {
	chunks []string
	mu     sync.Mutex
}

// NewStreamCollector creates a new stream collector
func NewStreamCollector() *StreamCollector {
	return &StreamCollector{
		chunks: make([]string, 0, 100),
	}
}

// Append adds an SSE chunk to the collector
func (s *StreamCollector) Append(chunk string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chunks = append(s.chunks, chunk)
}

// Reassemble reconstructs a complete response from collected SSE chunks
// Implements the reassemble_sse_to_message logic from mitmproxy reference
func (s *StreamCollector) Reassemble() (map[string]interface{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sseText := strings.Join(s.chunks, "")
	return reassembleSSEToMessage(sseText)
}

// reassembleSSEToMessage parses SSE events and reconstructs the complete message
func reassembleSSEToMessage(sseText string) (map[string]interface{}, error) {
	message := make(map[string]interface{})
	contentBlocks := make(map[int]map[string]interface{})
	toolJSONFragments := make(map[int][]string)

	// Split by event boundaries
	eventRegex := regexp.MustCompile(`\n\nevent:`)
	eventBlocks := eventRegex.Split(sseText, -1)

	for i, block := range eventBlocks {
		if i > 0 {
			block = "event:" + block
		}
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}

		eventType, dataJSON := parseSSEBlock(block)
		if eventType == "" || dataJSON == "" {
			continue
		}

		var data map[string]interface{}
		if err := json.Unmarshal([]byte(dataJSON), &data); err != nil {
			continue
		}

		processSSEEvent(eventType, data, message, contentBlocks, toolJSONFragments)
	}

	// Assemble final content list in index order
	var contentList []interface{}
	for i := 0; i < len(contentBlocks); i++ {
		if block, ok := contentBlocks[i]; ok {
			contentList = append(contentList, block)
		}
	}
	message["content"] = contentList

	return message, nil
}

// parseSSEBlock extracts event type and data from an SSE block
func parseSSEBlock(block string) (eventType string, dataJSON string) {
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "event:") {
			eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			dataJSON = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
	return
}

// processSSEEvent handles different SSE event types
func processSSEEvent(
	eventType string,
	data map[string]interface{},
	message map[string]interface{},
	contentBlocks map[int]map[string]interface{},
	toolJSONFragments map[int][]string,
) {
	switch eventType {
	case "message_start":
		if msg, ok := data["message"].(map[string]interface{}); ok {
			message["id"] = msg["id"]
			message["type"] = getOrDefault(msg, "type", "message")
			message["role"] = getOrDefault(msg, "role", "assistant")
			message["model"] = msg["model"]
			message["stop_reason"] = msg["stop_reason"]
			message["stop_sequence"] = msg["stop_sequence"]
			if usage, ok := msg["usage"].(map[string]interface{}); ok {
				message["usage"] = usage
			}
		}

	case "content_block_start":
		idx := int(getFloat(data, "index"))
		if cb, ok := data["content_block"].(map[string]interface{}); ok {
			blockType := cb["type"]
			switch blockType {
			case "text":
				contentBlocks[idx] = map[string]interface{}{
					"type": "text",
					"text": getOrDefault(cb, "text", ""),
				}
			case "tool_use":
				contentBlocks[idx] = map[string]interface{}{
					"type":  "tool_use",
					"id":    cb["id"],
					"name":  cb["name"],
					"input": make(map[string]interface{}),
				}
				toolJSONFragments[idx] = make([]string, 0)
			case "thinking":
				contentBlocks[idx] = map[string]interface{}{
					"type":     "thinking",
					"thinking": getOrDefault(cb, "thinking", ""),
				}
			default:
				contentBlocks[idx] = cb
			}
		}

	case "content_block_delta":
		idx := int(getFloat(data, "index"))
		if delta, ok := data["delta"].(map[string]interface{}); ok {
			deltaType := delta["type"]
			switch deltaType {
			case "text_delta":
				if block, ok := contentBlocks[idx]; ok {
					if text, ok := block["text"].(string); ok {
						block["text"] = text + getString(delta, "text")
					}
				}
			case "thinking_delta":
				if block, ok := contentBlocks[idx]; ok {
					if thinking, ok := block["thinking"].(string); ok {
						block["thinking"] = thinking + getString(delta, "thinking")
					}
				}
			case "input_json_delta":
				if partial, ok := delta["partial_json"].(string); ok {
					toolJSONFragments[idx] = append(toolJSONFragments[idx], partial)
				}
			}
		}

	case "content_block_stop":
		idx := int(getFloat(data, "index"))
		if fragments, ok := toolJSONFragments[idx]; ok {
			raw := strings.Join(fragments, "")
			if raw != "" {
				var input interface{}
				if err := json.Unmarshal([]byte(raw), &input); err == nil {
					contentBlocks[idx]["input"] = input
				} else {
					contentBlocks[idx]["input"] = raw
					contentBlocks[idx]["_input_parse_error"] = true
				}
			}
			delete(toolJSONFragments, idx)
		}

	case "message_delta":
		if delta, ok := data["delta"].(map[string]interface{}); ok {
			if stopReason, ok := delta["stop_reason"]; ok {
				message["stop_reason"] = stopReason
			}
			if stopSeq, ok := delta["stop_sequence"]; ok {
				message["stop_sequence"] = stopSeq
			}
		}
		if usage, ok := data["usage"].(map[string]interface{}); ok {
			if existing, ok := message["usage"].(map[string]interface{}); ok {
				for k, v := range usage {
					existing[k] = v
				}
			} else {
				message["usage"] = usage
			}
		}
	}
}

// Helper functions
func getOrDefault(m map[string]interface{}, key string, defaultVal interface{}) interface{} {
	if v, ok := m[key]; ok {
		return v
	}
	return defaultVal
}

func getFloat(m map[string]interface{}, key string) float64 {
	if v, ok := m[key].(float64); ok {
		return v
	}
	return 0
}

func getString(m map[string]interface{}, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}
