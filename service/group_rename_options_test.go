package service

import (
	"strings"
	"testing"
)

func TestRenameTopLevelKey_PreservesOrder(t *testing.T) {
	in := `{"default":1,"vip":1.2,"svip":1.5,"premium":2}`
	out, changed, err := renameTopLevelKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	expected := `{"default":1,"pro":1.2,"svip":1.5,"premium":2}`
	if out != expected {
		t.Fatalf("expected %s, got %s", expected, out)
	}
}

func TestRenameTopLevelKey_NotFound(t *testing.T) {
	in := `{"default":1,"vip":1.2}`
	out, changed, err := renameTopLevelKey(in, "missing", "pro")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if changed {
		t.Fatalf("expected changed=false")
	}
	if out != in {
		t.Fatalf("expected unchanged, got %s", out)
	}
}

func TestRenameTopLevelKey_PartialMatchSafety(t *testing.T) {
	// "def" 不应误伤 "default"
	in := `{"default":1,"vip":1.2}`
	out, changed, err := renameTopLevelKey(in, "def", "ghi")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("must not match prefix")
	}
	if !strings.Contains(out, `"default":1`) {
		t.Fatal("default key must remain intact")
	}
}

func TestRenameTopLevelKey_StringValues(t *testing.T) {
	in := `{"default":"默认分组","vip":"vip分组"}`
	out, changed, err := renameTopLevelKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if !strings.Contains(out, `"pro":"vip分组"`) {
		t.Fatalf("got %s", out)
	}
}

func TestRenameNestedKey_OuterAndInner(t *testing.T) {
	// GroupGroupRatio: {"vip": {"default": 0.9, "vip": 1.0}}
	in := `{"vip":{"default":0.9,"vip":1.0},"premium":{"vip":0.5}}`
	out, changed, err := renameNestedKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if !strings.Contains(out, `"pro":{`) {
		t.Fatalf("outer key not renamed: %s", out)
	}
	if strings.Contains(out, `"vip":`) {
		t.Fatalf("inner vip key not renamed: %s", out)
	}
	if !strings.Contains(out, `"default":0.9`) {
		t.Fatalf("default key broken: %s", out)
	}
}

func TestRenameNestedKey_NoChange(t *testing.T) {
	in := `{"premium":{"default":1.0}}`
	out, changed, err := renameNestedKey(in, "vip", "pro")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("expected unchanged")
	}
	if out != in {
		t.Fatalf("expected identical, got %s", out)
	}
}

func TestRenameInArray_Match(t *testing.T) {
	in := `["default","vip","premium"]`
	out, changed, err := renameInArray(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if out != `["default","pro","premium"]` {
		t.Fatalf("got %s", out)
	}
}

func TestRenameInArray_NoMatch(t *testing.T) {
	in := `["default","vip"]`
	out, changed, err := renameInArray(in, "missing", "pro")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("expected unchanged")
	}
	if out != in {
		t.Fatalf("got %s", out)
	}
}

func TestRenameSpecialUsableKey_OuterAndPrefixedInner(t *testing.T) {
	in := `{"vip":{"+:premium":"a","-:default":"b","+:vip":"c"}}`
	out, changed, err := renameSpecialUsableKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if !strings.Contains(out, `"pro":{`) {
		t.Fatalf("outer not renamed: %s", out)
	}
	if !strings.Contains(out, `"+:pro":"c"`) {
		t.Fatalf("inner +:vip not renamed: %s", out)
	}
	if !strings.Contains(out, `"+:premium":"a"`) {
		t.Fatalf("+:premium broken: %s", out)
	}
	if !strings.Contains(out, `"-:default":"b"`) {
		t.Fatalf("-:default broken: %s", out)
	}
}

func TestRenameSpecialUsableKey_OuterOnlyHit(t *testing.T) {
	in := `{"vip":{"+:premium":"a"}}`
	out, changed, err := renameSpecialUsableKey(in, "vip", "pro")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if !strings.Contains(out, `"pro":`) {
		t.Fatalf("got %s", out)
	}
}

func TestRenameTopLevelKey_OldEqualsNew(t *testing.T) {
	in := `{"vip":1.0,"default":1.0}`
	out, changed, err := renameTopLevelKey(in, "vip", "vip")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("expected changed=false when old==new")
	}
	if out != in {
		t.Fatalf("expected unchanged, got %s", out)
	}
}

func TestRenameTopLevelKey_EmptyInput(t *testing.T) {
	out, changed, err := renameTopLevelKey("", "vip", "pro")
	if err != nil || changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if out != "" {
		t.Fatalf("expected empty preserved, got %s", out)
	}
}

func TestRenameTopLevelKey_InvalidJSON(t *testing.T) {
	out, changed, err := renameTopLevelKey("{not json", "vip", "pro")
	if err == nil {
		t.Fatal("expected error on invalid json")
	}
	if changed {
		t.Fatal("expected changed=false on error")
	}
	if out != "{not json" {
		t.Fatalf("expected raw preserved, got %s", out)
	}
}

func TestRenameNestedKey_OldEqualsNew(t *testing.T) {
	in := `{"vip":{"default":1.0}}`
	out, changed, err := renameNestedKey(in, "vip", "vip")
	if err != nil || changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if !strings.Contains(out, `"vip":`) {
		t.Fatal("vip key should still be present")
	}
}

func TestRenameNestedKey_NewKeyConflict(t *testing.T) {
	// 改名到已存在 key——会覆盖原值。这是预期行为（前端验证应避免，后端需可见）
	in := `{"old_grp":{"a":1.0},"existing":{"b":2.0}}`
	out, changed, err := renameNestedKey(in, "old_grp", "existing")
	if err != nil || !changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	// existing 被覆盖
	if !strings.Contains(out, `"existing":{"a":1.0}`) {
		t.Fatalf("got %s", out)
	}
	if strings.Contains(out, `"old_grp":`) {
		t.Fatalf("old key should be deleted, got %s", out)
	}
}

func TestRenameInArray_OldEqualsNew(t *testing.T) {
	in := `["vip","default"]`
	out, changed, err := renameInArray(in, "vip", "vip")
	if err != nil || changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if out != in {
		t.Fatalf("got %s", out)
	}
}

func TestRenameSpecialUsableKey_OldEqualsNew(t *testing.T) {
	in := `{"vip":{"+:premium":"a"}}`
	out, changed, err := renameSpecialUsableKey(in, "vip", "vip")
	if err != nil || changed {
		t.Fatalf("err=%v changed=%v", err, changed)
	}
	if !strings.Contains(out, `"vip":`) {
		t.Fatal("vip key must remain")
	}
}
