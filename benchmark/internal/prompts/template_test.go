package prompts

import (
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDir_AndRenderRandom(t *testing.T) {
	lib, err := LoadDir(filepath.Join("testdata"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if _, ok := lib.ByCategory["article"]; !ok {
		t.Fatalf("article category missing")
	}
	rng := rand.New(rand.NewSource(1))
	out, err := lib.Render(rng, []string{"article"}, "")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if out.Category != "article" || out.System == "" || out.User == "" {
		t.Fatalf("render output incomplete: %+v", out)
	}
	if strings.Contains(out.User, "{{.") {
		t.Errorf("placeholders left unrendered: %s", out.User)
	}
}
