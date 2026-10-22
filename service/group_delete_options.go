package service

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// deleteOptionRewriter 是一个 option JSON 的删除改写函数签名。
// 返回 (新值, 是否有变更, 错误)。
type deleteOptionRewriter func(rawJSON, groupName string) (string, bool, error)

// deleteOptionKeyRewriters 返回所有可能引用分组名的 option key 与对应的删除改写函数。
// key 集合与 optionKeyRewriters（rename 用）保持一致，两者必须同步维护：
// 任何一个 key 漏在这里，分组删除后都会留下能让它「复活」的残留配置。
func deleteOptionKeyRewriters() map[string]deleteOptionRewriter {
	return map[string]deleteOptionRewriter{
		"GroupRatio":                 deleteTopLevelKey,
		"TopupGroupRatio":            deleteTopLevelKey,
		"UserUsableGroups":           deleteTopLevelKey,
		"ModelRequestRateLimitGroup": deleteTopLevelKey,
		"GroupGroupRatio":            deleteNestedKey,
		"TagUsableGroups":            deleteNestedKey,
		"AutoGroups":                 deleteFromArray,
		"group_ratio_setting.group_special_usable_group": deleteSpecialUsableKey,
	}
}

// deleteTopLevelKey 删除顶层 JSON object 中名为 groupName 的 key，保 key 顺序。
// 适用 GroupRatio / TopupGroupRatio / UserUsableGroups / ModelRequestRateLimitGroup。
//
// 流式改写而非 map 往返：Go map 无序，用 map 会打乱分组在设置页表格中的展示顺序
// （GetGroupRatioOrderedKeys 依赖 JSON 字面顺序）。
func deleteTopLevelKey(rawJSON, groupName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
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
		if key == groupName {
			changed = true
			continue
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
	if !changed {
		return rawJSON, false, nil
	}
	return buf.String(), true, nil
}

// deleteNestedKey 删除嵌套二层 JSON object 中的 groupName：外层 key 与所有内层 key 都删。
// 适用 GroupGroupRatio（外层=用户分组，内层=使用分组）
// 与 TagUsableGroups（外层=标签，内层=可用分组）。
//
// 两侧都必须删：该分组既可能作为「被配置的主体」出现在外层，
// 也可能作为「被授予的目标」出现在内层，漏掉内层会让分组对相应标签/用户继续可见。
//
// 内层被删空后一并移除该外层键，避免留下 {"vip":{}} 这类空壳。
func deleteNestedKey(rawJSON, groupName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	var parsed map[string]json.RawMessage
	if err := common.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return rawJSON, false, err
	}
	changed := false

	if _, ok := parsed[groupName]; ok {
		delete(parsed, groupName)
		changed = true
	}

	for outer, raw := range parsed {
		var inner map[string]json.RawMessage
		if err := common.Unmarshal(raw, &inner); err != nil {
			continue
		}
		if _, ok := inner[groupName]; !ok {
			continue
		}
		delete(inner, groupName)
		changed = true
		if len(inner) == 0 {
			delete(parsed, outer)
			continue
		}
		b, err := common.Marshal(inner)
		if err != nil {
			return rawJSON, false, err
		}
		parsed[outer] = b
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

// deleteFromArray 从字符串数组中移除等于 groupName 的元素。适用 AutoGroups。
func deleteFromArray(rawJSON, groupName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	var arr []string
	if err := common.Unmarshal([]byte(rawJSON), &arr); err != nil {
		return rawJSON, false, err
	}
	kept := make([]string, 0, len(arr))
	changed := false
	for _, v := range arr {
		if v == groupName {
			changed = true
			continue
		}
		kept = append(kept, v)
	}
	if !changed {
		return rawJSON, false, nil
	}
	out, err := common.Marshal(kept)
	if err != nil {
		return rawJSON, false, err
	}
	return string(out), true, nil
}

// deleteSpecialUsableKey 删除 GroupSpecialUsableGroup 中对 groupName 的引用。
// 外层 key 是用户分组名；内层 key 是带前缀（"+:" / "-:" / 无）的分组名，三种前缀全删。
//
// Why 必须处理此 key：内层的 "+:X" 能让 X 对特定用户分组绕过 UserUsableGroups 生效，
// 漏掉它等于分组没删干净——删除后该分组仍会出现在部分用户的可用列表中。
func deleteSpecialUsableKey(rawJSON, groupName string) (string, bool, error) {
	if strings.TrimSpace(rawJSON) == "" {
		return rawJSON, false, nil
	}
	var parsed map[string]map[string]string
	if err := common.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return rawJSON, false, err
	}
	changed := false

	if _, ok := parsed[groupName]; ok {
		delete(parsed, groupName)
		changed = true
	}

	for outer, inner := range parsed {
		newInner := make(map[string]string, len(inner))
		innerChanged := false
		for k, v := range inner {
			groupPart := k
			switch {
			case strings.HasPrefix(k, "+:"):
				groupPart = k[2:]
			case strings.HasPrefix(k, "-:"):
				groupPart = k[2:]
			}
			if groupPart == groupName {
				innerChanged = true
				continue
			}
			newInner[k] = v
		}
		if !innerChanged {
			continue
		}
		changed = true
		if len(newInner) == 0 {
			delete(parsed, outer)
			continue
		}
		parsed[outer] = newInner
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
