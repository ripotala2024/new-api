package modeltest

import "testing"

func TestLoadPrompts(t *testing.T) {
	m, err := loadPrompts()
	if err != nil {
		t.Fatal(err)
	}
	wantCats := []string{"identity", "iq", "probe", "img", "custom"}
	if len(m) != len(wantCats) {
		t.Fatalf("want %d categories, got %d", len(wantCats), len(m))
	}
	for _, c := range wantCats {
		if _, ok := m[c]; !ok {
			t.Errorf("missing category %q", c)
		}
	}
	// iq 模板含非空标准答案
	for _, tpl := range m["iq"] {
		if tpl.Answer == "" {
			t.Errorf("iq template %q missing answer", tpl.Title)
		}
	}
}
