package service

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// renameTopLevelKey 改写顶层 JSON object 中名为 oldName 的 key 为 newName，保 key 顺序。
// 适用 GroupRatio / TopupGroupRatio / UserUsableGroups / ModelRequestRateLimitGroup。
// 输入空串或非 object JSON 时返回原值，changed=false。
func renameTopLevelKey(rawJSON, oldName, newName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	if oldName == newName {
		return rawJSON, false, nil
	}
	dec := json.NewDecoder(strings.NewReader(rawJSON))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return rawJSON, false, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return rawJSON, false, nil
	}

	var buf bytes.Buffer
	buf.WriteByte('{')
	first := true
	changed := false
	for dec.More() {
		ktok, err := dec.Token()
		if err != nil {
			return rawJSON, false, err
		}
		key, ok := ktok.(string)
		if !ok {
			return rawJSON, false, nil
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return rawJSON, false, err
		}
		if key == oldName {
			key = newName
			changed = true
		}
		if !first {
			buf.WriteByte(',')
		}
		first = false
		kBytes, _ := common.Marshal(key)
		buf.Write(kBytes)
		buf.WriteByte(':')
		buf.Write(val)
	}
	buf.WriteByte('}')
	return buf.String(), changed, nil
}

// renameNestedKey 改写嵌套二层 JSON object：外层 key 与所有内层 object 的 key
// 适用 GroupGroupRatio / TagUsableGroups。
func renameNestedKey(rawJSON, oldName, newName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	if oldName == newName {
		return rawJSON, false, nil
	}
	var parsed map[string]json.RawMessage
	if err := common.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return rawJSON, false, err
	}
	changed := false

	if v, ok := parsed[oldName]; ok {
		parsed[newName] = v
		delete(parsed, oldName)
		changed = true
	}

	for outer, raw := range parsed {
		var inner map[string]json.RawMessage
		if err := common.Unmarshal(raw, &inner); err != nil {
			continue
		}
		innerChanged := false
		if v, ok := inner[oldName]; ok {
			inner[newName] = v
			delete(inner, oldName)
			innerChanged = true
		}
		if innerChanged {
			b, err := common.Marshal(inner)
			if err != nil {
				return rawJSON, false, err
			}
			parsed[outer] = b
			changed = true
		}
	}

	if !changed {
		return rawJSON, false, nil
	}
	out, err := common.Marshal(parsed)
	if err != nil {
		return rawJSON, false, err
	}
	return string(out), true, nil
}

// renameInArray 改写字符串数组中等于 oldName 的元素为 newName。适用 AutoGroups。
func renameInArray(rawJSON, oldName, newName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	if oldName == newName {
		return rawJSON, false, nil
	}
	var arr []string
	if err := common.Unmarshal([]byte(rawJSON), &arr); err != nil {
		return rawJSON, false, err
	}
	changed := false
	for i, v := range arr {
		if v == oldName {
			arr[i] = newName
			changed = true
		}
	}
	if !changed {
		return rawJSON, false, nil
	}
	out, err := common.Marshal(arr)
	if err != nil {
		return rawJSON, false, err
	}
	return string(out), true, nil
}

// renameSpecialUsableKey 改写 GroupSpecialUsableGroup 结构。
// 外层 key 是分组名；内层 key 是带前缀（"+:" 或 "-:"）的分组名。
func renameSpecialUsableKey(rawJSON, oldName, newName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	if oldName == newName {
		return rawJSON, false, nil
	}
	var parsed map[string]map[string]string
	if err := common.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return rawJSON, false, err
	}
	changed := false

	if v, ok := parsed[oldName]; ok {
		parsed[newName] = v
		delete(parsed, oldName)
		changed = true
	}

	for outer, inner := range parsed {
		newInner := make(map[string]string, len(inner))
		innerChanged := false
		for k, v := range inner {
			prefix := ""
			groupPart := k
			switch {
			case strings.HasPrefix(k, "+:"):
				prefix = "+:"
				groupPart = k[2:]
			case strings.HasPrefix(k, "-:"):
				prefix = "-:"
				groupPart = k[2:]
			}
			if groupPart == oldName {
				newInner[prefix+newName] = v
				innerChanged = true
			} else {
				newInner[k] = v
			}
		}
		if innerChanged {
			parsed[outer] = newInner
			changed = true
		}
	}

	if !changed {
		return rawJSON, false, nil
	}
	out, err := common.Marshal(parsed)
	if err != nil {
		return rawJSON, false, err
	}
	return string(out), true, nil
}
