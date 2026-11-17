package modeltest

import "testing"

func TestProviderOf(t *testing.T) {
	cases := map[string]string{
		"gpt-image-2":     protocolOpenAIImages,
		"gpt-5.5":         protocolOpenAIChat,
		"claude-opus-4-8": protocolClaudeMessages,
		"gemini-3.1-pro":  protocolGeminiContent,
		"custom-x":        protocolOpenAIChat,
		"deepseek-chat":   protocolOpenAIChat,
	}
	for model, want := range cases {
		if got := providerOf(model); got != want {
			t.Errorf("providerOf(%q)=%q, want %q", model, got, want)
		}
	}
}

func TestBuiltinCatalog(t *testing.T) {
	cats := builtinCatalog()
	if len(cats) != 11 {
		t.Fatalf("want 11 categories, got %d", len(cats))
	}
	var img *Category
	for i := range cats {
		if cats[i].Key == "img" {
			img = &cats[i]
		}
		for _, model := range cats[i].Models {
			if !validateSelection(model.Mode, model.Protocol) {
				t.Errorf("%s/%s has invalid mode=%s protocol=%s", cats[i].Key, model.Name, model.Mode, model.Protocol)
			}
		}
	}
	if img == nil || len(img.Models) == 0 || img.Models[0].Mode != modeImage {
		t.Fatalf("image category missing")
	}
}

func TestValidateSelection(t *testing.T) {
	if !validateSelection(modeText, protocolClaudeMessages) {
		t.Fatal("text + claude should be valid")
	}
	if validateSelection(modeImage, protocolOpenAIChat) {
		t.Fatal("image + chat should be invalid")
	}
}
