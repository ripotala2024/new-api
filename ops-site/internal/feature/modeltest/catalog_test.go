package modeltest

import "testing"

func TestProviderOf(t *testing.T) {
	cases := map[string]string{
		"gpt-image-2":       "image",
		"gpt-5.5":           "openai",
		"claude-opus-4-8":   "claude",
		"gemini-3.1-pro":    "gemini",
		"custom-x":          "openai",
		"deepseek-chat":     "openai",
	}
	for model, want := range cases {
		if got := providerOf(model); got != want {
			t.Errorf("providerOf(%q)=%q, want %q", model, got, want)
		}
	}
}

func TestBuiltinCatalog(t *testing.T) {
	cats := builtinCatalog()
	if len(cats) != 4 {
		t.Fatalf("want 4 categories, got %d", len(cats))
	}
	var img *Category
	for i := range cats {
		if cats[i].Key == "img" {
			img = &cats[i]
		}
	}
	if img == nil || !img.IsImg {
		t.Errorf("img category missing or IsImg=false")
	}
}
