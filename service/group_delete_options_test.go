package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeleteTopLevelKey(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		group     string
		want      string
		wantChang bool
	}{
		{
			// 删除后必须保持剩余键的原始顺序：GetGroupRatioOrderedKeys 依赖 JSON
			// 字面顺序决定设置页表格的展示次序
			name:      "保序删除中间键",
			in:        `{"default":1,"vip":1.2,"svip":1.5,"premium":2}`,
			group:     "vip",
			want:      `{"default":1,"svip":1.5,"premium":2}`,
			wantChang: true,
		},
		{
			name:      "删除首键",
			in:        `{"vip":1.2,"default":1}`,
			group:     "vip",
			want:      `{"default":1}`,
			wantChang: true,
		},
		{
			name:      "删除唯一键得到空对象",
			in:        `{"vip":1.2}`,
			group:     "vip",
			want:      `{}`,
			wantChang: true,
		},
		{
			name:      "不存在时不变",
			in:        `{"default":1,"vip":1.2}`,
			group:     "missing",
			want:      `{"default":1,"vip":1.2}`,
			wantChang: false,
		},
		{
			// 分组名互为前缀时不得误伤
			name:      "前缀不误伤",
			in:        `{"default":1,"A-测试":1,"A-测试2":2}`,
			group:     "A-测试",
			want:      `{"default":1,"A-测试2":2}`,
			wantChang: true,
		},
		{
			name:      "空字符串输入",
			in:        ``,
			group:     "vip",
			want:      ``,
			wantChang: false,
		},
		{
			name:      "字符串值（UserUsableGroups 形态）",
			in:        `{"default":"默认分组","vip":"vip分组"}`,
			group:     "vip",
			want:      `{"default":"默认分组"}`,
			wantChang: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, changed, err := deleteTopLevelKey(tc.in, tc.group)
			require.NoError(t, err)
			assert.Equal(t, tc.wantChang, changed)
			assert.Equal(t, tc.want, out)
		})
	}
}

// TestDeleteNestedKey_BothSides 锁定嵌套结构两侧都删的契约。
// 该分组既可能作为「被配置的主体」出现在外层，也可能作为「被授予的目标」
// 出现在内层；漏删内层会让分组对相应标签/用户继续可见。
func TestDeleteNestedKey_BothSides(t *testing.T) {
	in := `{"vip":{"default":0.5,"svip":0.8},"svip":{"vip":0.6,"default":0.9}}`
	out, changed, err := deleteNestedKey(in, "vip")
	require.NoError(t, err)
	require.True(t, changed)

	var parsed map[string]map[string]json.Number
	require.NoError(t, json.Unmarshal([]byte(out), &parsed))

	_, outerExists := parsed["vip"]
	assert.False(t, outerExists, "外层 vip 必须被删除")

	svip, ok := parsed["svip"]
	require.True(t, ok, "未命中的外层键必须保留")
	_, innerExists := svip["vip"]
	assert.False(t, innerExists, "内层 vip 必须被删除")
	assert.Contains(t, svip, "default", "内层其他键必须保留")
}

// TestDeleteNestedKey_EmptyInnerDropsOuter 内层被删空后一并移除外层键，
// 避免留下 {"vip":{}} 这类空壳配置。
func TestDeleteNestedKey_EmptyInnerDropsOuter(t *testing.T) {
	in := `{"svip":{"vip":0.6}}`
	out, changed, err := deleteNestedKey(in, "vip")
	require.NoError(t, err)
	require.True(t, changed)

	var parsed map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(out), &parsed))
	assert.Empty(t, parsed, "内层清空后外层键应一并移除")
}

func TestDeleteNestedKey_NotFound(t *testing.T) {
	in := `{"vip":{"default":0.5}}`
	out, changed, err := deleteNestedKey(in, "missing")
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Equal(t, in, out)
}

// TestDeleteNestedKey_TagUsableGroups TagUsableGroups 与 GroupGroupRatio 共用
// 同一改写函数，但内层值是字符串（描述）而非数字，需确认不受值类型影响。
func TestDeleteNestedKey_TagUsableGroups(t *testing.T) {
	in := `{"default":{"vip":"vip分组","svip":"svip分组"}}`
	out, changed, err := deleteNestedKey(in, "vip")
	require.NoError(t, err)
	require.True(t, changed)

	var parsed map[string]map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &parsed))
	assert.NotContains(t, parsed["default"], "vip")
	assert.Contains(t, parsed["default"], "svip")
}

func TestDeleteFromArray(t *testing.T) {
	cases := []struct {
		name      string
		in        string
		group     string
		want      string
		wantChang bool
	}{
		{"移除中间元素", `["a","vip","b"]`, "vip", `["a","b"]`, true},
		{"移除唯一元素", `["vip"]`, "vip", `[]`, true},
		{"不存在时不变", `["a","b"]`, "vip", `["a","b"]`, false},
		{"前缀不误伤", `["A-测试","A-测试2"]`, "A-测试", `["A-测试2"]`, true},
		{"空输入", ``, "vip", ``, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, changed, err := deleteFromArray(tc.in, tc.group)
			require.NoError(t, err)
			assert.Equal(t, tc.wantChang, changed)
			assert.Equal(t, tc.want, out)
		})
	}
}

// TestDeleteSpecialUsableKey_AllPrefixes 锁定三种前缀全删的契约。
// "+:X" 能让 X 对特定用户分组绕过 UserUsableGroups 生效，漏删等于分组没删干净。
func TestDeleteSpecialUsableKey_AllPrefixes(t *testing.T) {
	in := `{"premium":{"+:vip":"加分组","-:vip":"remove","vip":"追加","+:other":"保留"}}`
	out, changed, err := deleteSpecialUsableKey(in, "vip")
	require.NoError(t, err)
	require.True(t, changed)

	var parsed map[string]map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &parsed))
	inner := parsed["premium"]
	assert.NotContains(t, inner, "+:vip")
	assert.NotContains(t, inner, "-:vip")
	assert.NotContains(t, inner, "vip")
	assert.Contains(t, inner, "+:other", "其他分组的规则必须保留")
}

// TestDeleteSpecialUsableKey_OuterKey 外层 key 是用户分组名，该分组被删时整条移除。
func TestDeleteSpecialUsableKey_OuterKey(t *testing.T) {
	in := `{"vip":{"+:exclusive":"专属"},"premium":{"+:other":"保留"}}`
	out, changed, err := deleteSpecialUsableKey(in, "vip")
	require.NoError(t, err)
	require.True(t, changed)

	var parsed map[string]map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &parsed))
	assert.NotContains(t, parsed, "vip")
	assert.Contains(t, parsed, "premium")
}

func TestDeleteSpecialUsableKey_EmptyInnerDropsOuter(t *testing.T) {
	in := `{"premium":{"+:vip":"加分组"}}`
	out, changed, err := deleteSpecialUsableKey(in, "vip")
	require.NoError(t, err)
	require.True(t, changed)

	var parsed map[string]map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &parsed))
	assert.Empty(t, parsed)
}

func TestDeleteSpecialUsableKey_PrefixSafety(t *testing.T) {
	// "+:A-测试" 不应因删除 "A-测试2" 而被误删
	in := `{"premium":{"+:A-测试":"a","+:A-测试2":"b"}}`
	out, changed, err := deleteSpecialUsableKey(in, "A-测试2")
	require.NoError(t, err)
	require.True(t, changed)

	var parsed map[string]map[string]string
	require.NoError(t, json.Unmarshal([]byte(out), &parsed))
	assert.Contains(t, parsed["premium"], "+:A-测试")
	assert.NotContains(t, parsed["premium"], "+:A-测试2")
}

// TestDeleteOptionKeyRewriters_CoversRenameKeys 两张 rewriter 表必须覆盖同一组
// option key。任何一个 key 只出现在 rename 表里，分组删除后都会留下能让它
// 「复活」的残留配置。
func TestDeleteOptionKeyRewriters_CoversRenameKeys(t *testing.T) {
	deleteKeys := deleteOptionKeyRewriters()
	for key := range optionKeyRewriters() {
		assert.Contains(t, deleteKeys, key, "delete rewriter 缺少 option key: %s", key)
	}
	assert.Len(t, deleteKeys, len(optionKeyRewriters()))
}

func TestValidateDelete(t *testing.T) {
	cases := []struct {
		name    string
		group   string
		wantErr string
	}{
		{"空名", "", "空"},
		{"保留分组 default", "default", "保留"},
		{"保留分组 auto", "auto", "保留"},
		{"两端空白后为空", "   ", "空"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateDelete(tc.group)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}

	assert.NoError(t, validateDelete("vip"))
}
