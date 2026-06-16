package modeltest

import "testing"

func TestLoadPrompts(t *testing.T) {
	cats, err := loadPrompts()
	if err != nil {
		t.Fatal(err)
	}
	wantNames := []string{"身份核验", "智力测试", "能力探测", "画图", "自定义"}
	if len(cats) != len(wantNames) {
		t.Fatalf("want %d categories, got %d", len(wantNames), len(cats))
	}
	for i, want := range wantNames {
		if cats[i].Name != want {
			t.Errorf("cats[%d].Name=%q, want %q", i, cats[i].Name, want)
		}
	}
	// 智力测试模板含非空标准答案
	for _, cat := range cats {
		if cat.Name == "智力测试" {
			for _, tpl := range cat.Templates {
				if tpl.Answer == "" {
					t.Errorf("智力测试 template %q missing answer", tpl.Title)
				}
			}
		}
	}
}
