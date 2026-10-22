package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRemainingGroupsAfterRemoval 锁定「摘掉某分组后剩余什么」的契约。
// 这是删除级联与影响分桶共用的核心判定：剩余为空 → become_empty 桶；
// 非空则首位成为新的 token.group（NormalizeGroups 不变式）。
func TestRemainingGroupsAfterRemoval(t *testing.T) {
	cases := []struct {
		name  string
		group string // token.group 单值列
		list  []string
		del   string
		want  []string
	}{
		{
			name:  "多分组删首位_剩余顶替",
			group: "X",
			list:  []string{"X", "A"},
			del:   "X",
			want:  []string{"A"},
		},
		{
			name:  "多分组删非首位_首位不变",
			group: "A",
			list:  []string{"A", "X"},
			del:   "X",
			want:  []string{"A"},
		},
		{
			name:  "唯一分组被删_变为空",
			group: "X",
			list:  []string{"X"},
			del:   "X",
			want:  []string{},
		},
		{
			name:  "三分组删中间_保持原序",
			group: "A",
			list:  []string{"A", "X", "B"},
			del:   "X",
			want:  []string{"A", "B"},
		},
		{
			// 存量令牌可能只有 group 而 groups 未回填（NormalizeGroups 的
			// 不变式仅在 Insert/Update 时建立）
			name:  "仅有group列_被删变为空",
			group: "X",
			list:  []string{},
			del:   "X",
			want:  []string{},
		},
		{
			name:  "group未被groups吸纳_视作首位",
			group: "A",
			list:  []string{"X"},
			del:   "X",
			want:  []string{"A"},
		},
		{
			name:  "脏数据重复项_保序去重",
			group: "A",
			list:  []string{"A", "X", "A", "B"},
			del:   "X",
			want:  []string{"A", "B"},
		},
		{
			name:  "脏数据空串_剔除",
			group: "A",
			list:  []string{"A", "", "X"},
			del:   "X",
			want:  []string{"A"},
		},
		{
			// 分组名互为前缀时不得误伤
			name:  "前缀不误伤",
			group: "A-测试",
			list:  []string{"A-测试", "A-测试2"},
			del:   "A-测试2",
			want:  []string{"A-测试"},
		},
		{
			name:  "删除不存在的分组_原样返回",
			group: "A",
			list:  []string{"A", "B"},
			del:   "X",
			want:  []string{"A", "B"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref := groupTokenRef{Id: 1, Group: tc.group, Groups: tc.list}
			got := remainingGroupsAfterRemoval(ref, tc.del)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestGroupImpactBucketing 锁定两种 kind 的分桶语义差异。
//
// delete 会级联（摘项后剩余顶替），故只看剩余是否为空；
// unselect 不级联（groups 原样保留），token.group 即该分组时
// middleware/auth.go 的可用性校验直接 403，请求走不到 channel_select
// 的多分组降级逻辑——同一令牌、同一失效分组，拖拽顺序不同后果截然不同。
func TestGroupImpactBucketing(t *testing.T) {
	cases := []struct {
		name       string
		kind       GroupImpactKind
		group      string
		list       []string
		wantBucket string
	}{
		{
			name:       "delete_还有其他分组",
			kind:       GroupImpactDelete,
			group:      "X",
			list:       []string{"X", "A"},
			wantBucket: GroupImpactBucketRemainOthers,
		},
		{
			name:       "delete_唯一分组变为空",
			kind:       GroupImpactDelete,
			group:      "X",
			list:       []string{"X"},
			wantBucket: GroupImpactBucketBecomeEmpty,
		},
		{
			name:       "unselect_首位失效_令牌完全不可用",
			kind:       GroupImpactUnselect,
			group:      "X",
			list:       []string{"X", "A"},
			wantBucket: GroupImpactBucketHeadBroken,
		},
		{
			name:       "unselect_非首位失效_仅少一个降级目标",
			kind:       GroupImpactUnselect,
			group:      "A",
			list:       []string{"A", "X"},
			wantBucket: GroupImpactBucketRemainOthers,
		},
		{
			name:       "unselect_唯一分组即首位",
			kind:       GroupImpactUnselect,
			group:      "X",
			list:       []string{"X"},
			wantBucket: GroupImpactBucketHeadBroken,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref := groupTokenRef{Id: 1, Group: tc.group, Groups: tc.list}
			got := classifyGroupImpact(ref, "X", tc.kind)
			assert.Equal(t, tc.wantBucket, got)
		})
	}
}

// TestGroupImpactUnselectHasNoBecomeEmpty unselect 不级联，groups 原样保留，
// 故不存在 become_empty 桶。若将来有人给 unselect 加了级联，此测试会失败，
// 提醒重新考虑「可逆操作不应产生不可逆后果」这一设计约束。
func TestGroupImpactUnselectHasNoBecomeEmpty(t *testing.T) {
	ref := groupTokenRef{Id: 1, Group: "X", Groups: []string{"X"}}
	bucket := classifyGroupImpact(ref, "X", GroupImpactUnselect)
	assert.NotEqual(t, GroupImpactBucketBecomeEmpty, bucket)
	assert.Equal(t, GroupImpactBucketHeadBroken, bucket)
}

// TestGetUserUsableGroupsFrom_InjectedBase 锁定注入式求值与线上求值同源。
// 影响分析靠注入「已移除该分组」的 base 来模拟取消勾选，若此函数被改成
// 复制一份判断逻辑，tag / special / 自身分组三段兜底必然与线上漂移。
func TestGetUserUsableGroupsFrom_InjectedBase(t *testing.T) {
	base := map[string]string{"default": "默认", "vip": "vip分组"}

	// 用户自身所属分组必须无条件可用，即便不在 base 中
	got := getUserUsableGroupsFrom(map[string]string{"default": "默认"}, "exclusive")
	assert.Contains(t, got, "exclusive", "用户自身分组必须兜底可用")

	// base 中移除后，非自身分组的用户将失去它
	withoutVip := make(map[string]string, len(base))
	for k, v := range base {
		withoutVip[k] = v
	}
	delete(withoutVip, "vip")
	got = getUserUsableGroupsFrom(withoutVip, "default")
	assert.NotContains(t, got, "vip", "移除后普通用户应失去该分组")

	// 但若用户自身就属于该分组，兜底分支使其仍然可用（unselect 的豁免路径之一）
	withoutVip2 := make(map[string]string)
	for k, v := range base {
		withoutVip2[k] = v
	}
	delete(withoutVip2, "vip")
	got = getUserUsableGroupsFrom(withoutVip2, "vip")
	assert.Contains(t, got, "vip", "用户自身分组不受 UserUsableGroups 移除影响")
}

// TestGetUserUsableGroups_NilBase 防御 base 为 nil 时不 panic。
func TestGetUserUsableGroups_NilBase(t *testing.T) {
	got := getUserUsableGroupsFrom(nil, "")
	require.NotNil(t, got)
	assert.Empty(t, got)

	got = getUserUsableGroupsFrom(nil, "vip")
	assert.Contains(t, got, "vip")
}
