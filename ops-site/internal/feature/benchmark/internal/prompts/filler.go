package prompts

import (
	"fmt"
	"math/rand"
	"os"
	"strings"
)

type Corpus struct {
	chunks []string
}

func LoadCorpus(path string) (*Corpus, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read corpus: %w", err)
	}
	return LoadCorpusBytes(raw)
}

// LoadCorpusBytes 从内存解析语料（embed 资源用此入口，与 LoadCorpus 共用切分逻辑）。
func LoadCorpusBytes(raw []byte) (*Corpus, error) {
	parts := strings.Split(string(raw), "\n\n")
	var chunks []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if len(p) > 0 {
			chunks = append(chunks, p)
		}
	}
	if len(chunks) == 0 {
		return nil, fmt.Errorf("corpus empty")
	}
	return &Corpus{chunks: chunks}, nil
}

// Stuff 随机拼接段落，直到 token 数 >= target；带上限保护避免极端膨胀。
func (c *Corpus) Stuff(rng *rand.Rand, target int) string {
	var b strings.Builder
	const maxIter = 4096
	const probeEvery = 4 // 每加 N 段估一次 token，避免过度膨胀
	added := 0
	for i := 0; i < maxIter; i++ {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(c.chunks[rng.Intn(len(c.chunks))])
		added++
		if added%probeEvery == 0 {
			if EstimateTokens(b.String()) >= target {
				return b.String()
			}
		}
	}
	return b.String()
}
