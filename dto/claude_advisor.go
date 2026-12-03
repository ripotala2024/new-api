package dto

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const ClaudeAdvisorToolType = "advisor_20260301"

var ErrClaudeAdvisorBillingNotReady = errors.New("advisor_billing_not_ready: Advisor is disabled until independent billing is available")

type ClaudeAdvisorTool struct {
	Index     int
	Model     string
	MaxUses   *int64
	MaxTokens *int64
}

// ClaudeAdvisorTools accepts the representations used by the Claude DTO and
// by native adapters. Only official server-tool definitions are interpreted;
// a function tool with the name "advisor" is not a hosted advisor.
func ClaudeAdvisorTools(tools any) ([]ClaudeAdvisorTool, error) {
	if tools == nil {
		return nil, nil
	}
	raw, err := common.Marshal(tools)
	if err != nil {
		return nil, fmt.Errorf("invalid Claude tools: %w", err)
	}
	return claudeAdvisorToolsFromJSON(raw)
}

func claudeAdvisorToolsFromJSON(raw []byte) ([]ClaudeAdvisorTool, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	root := gjson.ParseBytes(raw)
	if !root.IsArray() {
		// Preserve the existing validation path for unrelated tool shapes.
		return nil, nil
	}
	var out []ClaudeAdvisorTool
	for index, tool := range root.Array() {
		typ := tool.Get("type")
		if typ.Type != gjson.String || !strings.HasPrefix(typ.String(), "advisor_") {
			continue
		}
		if typ.String() != ClaudeAdvisorToolType || tool.Get("name").String() != "advisor" {
			return nil, errors.New("unsupported Claude Advisor tool definition")
		}
		model := tool.Get("model")
		if model.Type != gjson.String || strings.TrimSpace(model.String()) == "" ||
			model.String() != strings.TrimSpace(model.String()) || len(model.String()) > 256 {
			return nil, errors.New("invalid Claude Advisor model")
		}
		var limits struct {
			MaxUses   *int64 `json:"max_uses"`
			MaxTokens *int64 `json:"max_tokens"`
		}
		if err := common.Unmarshal([]byte(tool.Raw), &limits); err != nil {
			return nil, errors.New("invalid Claude Advisor limits")
		}
		if limits.MaxUses != nil && *limits.MaxUses <= 0 ||
			limits.MaxTokens != nil && *limits.MaxTokens < 1024 {
			return nil, errors.New("invalid Claude Advisor limits")
		}
		out = append(out, ClaudeAdvisorTool{Index: index, Model: model.String(), MaxUses: limits.MaxUses, MaxTokens: limits.MaxTokens})
	}
	return out, nil
}

// MapClaudeAdvisorToolModels rewrites only the hosted tool's model field,
// preserving unknown properties and raw JSON field order. The caller must
// apply authorization and pricing admission to the original and mapped IDs.
func MapClaudeAdvisorToolModels(raw json.RawMessage, modelMapping map[string]string) (json.RawMessage, []ClaudeAdvisorTool, error) {
	if len(raw) == 0 || !gjson.ValidBytes(raw) {
		return nil, nil, errors.New("invalid Claude tool JSON")
	}
	tools, err := claudeAdvisorToolsFromJSON(raw)
	if err != nil {
		return nil, nil, err
	}
	mapped := append([]byte(nil), raw...)
	for i := range tools {
		model := tools[i].Model
		seen := map[string]bool{model: true}
		for {
			next := modelMapping[model]
			if next == "" || next == model {
				break
			}
			if seen[next] {
				return nil, nil, errors.New("advisor model_mapping_contains_cycle")
			}
			seen[next] = true
			model = next
		}
		if strings.TrimSpace(model) != model || model == "" || len(model) > 256 {
			return nil, nil, errors.New("invalid mapped Claude Advisor model")
		}
		if model != tools[i].Model {
			mapped, err = sjson.SetBytes(mapped, fmt.Sprintf("%d.model", tools[i].Index), model)
			if err != nil {
				return nil, nil, fmt.Errorf("map Claude Advisor tool model: %w", err)
			}
		}
		tools[i].Model = model
	}
	return json.RawMessage(mapped), tools, nil
}

// These fail-closed guards are intentionally temporary: the protocol
// foundation must not enable hosted inference before settlement is wired.
func RejectClaudeAdvisorUntilBillingReady(tools any) error {
	advisors, err := ClaudeAdvisorTools(tools)
	if err != nil {
		return err
	}
	if len(advisors) > 0 {
		return ErrClaudeAdvisorBillingNotReady
	}
	return nil
}

// Check the final native wire body too, after all overrides and conversion.
func RejectClaudeAdvisorWireUntilBillingReady(body []byte) error {
	raw := gjson.GetBytes(body, "tools")
	advisors, err := claudeAdvisorToolsFromJSON([]byte(raw.Raw))
	if err != nil {
		return err
	}
	if len(advisors) > 0 {
		return ErrClaudeAdvisorBillingNotReady
	}
	return nil
}
