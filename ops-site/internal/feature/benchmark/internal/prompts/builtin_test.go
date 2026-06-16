package prompts

import (
	"math/rand"
	"testing"
)

// 验证内置题库 yaml 全部可加载且可渲染
func TestBuiltinLibrary_LoadsAndRenders(t *testing.T) {
	// 内核包搬入 ops-site 后，内置题库/语料迁至 feature 的 assets/ 目录（embed 源）。
	lib, err := LoadDir("../../assets/prompts")
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	expected := []string{"article", "novel", "paper", "code", "translate", "qa", "dialog"}
	for _, c := range expected {
		if _, ok := lib.ByCategory[c]; !ok {
			t.Errorf("missing category %q", c)
		}
	}
	corpus, err := LoadCorpus("../../assets/corpus/chunks.txt")
	if err != nil {
		t.Fatalf("corpus: %v", err)
	}
	rng := rand.New(rand.NewSource(7))
	for _, c := range expected {
		filler := corpus.Stuff(rng, 500)
		r, err := lib.Render(rng, []string{c}, filler)
		if err != nil {
			t.Errorf("render %s: %v", c, err)
			continue
		}
		if r.System == "" || r.User == "" {
			t.Errorf("%s rendered empty: %+v", c, r)
		}
	}
}
