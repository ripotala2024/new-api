package prompts

import (
	"math/rand"
	"path/filepath"
	"testing"
)

func TestStuff_ConvergesToTarget(t *testing.T) {
	corpus, err := LoadCorpus(filepath.Join("testdata", "chunks.txt"))
	if err != nil {
		t.Fatalf("corpus: %v", err)
	}
	rng := rand.New(rand.NewSource(42))
	got := corpus.Stuff(rng, 2000)
	tk := EstimateTokens(got)
	if tk < 2000 {
		t.Errorf("tokens = %d, want >= 2000", tk)
	}
	if tk > 3000 {
		t.Errorf("tokens = %d, expected <= 3000 (over-shoot)", tk)
	}
}
