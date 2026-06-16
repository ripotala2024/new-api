package portal

import "testing"

func TestTitleIsAssociatedSystem(t *testing.T) {
	if got := NewFeature().Title(); got != "关联系统" {
		t.Errorf("Title() = %q, want 关联系统", got)
	}
	if got := NewFeature().ID(); got != "portal" {
		t.Errorf("ID() = %q, want portal（路由兼容不可变）", got)
	}
}
