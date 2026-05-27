package main

import (
	"fmt"
	"math/rand"

	"github.com/QuantumNous/new-api/benchmark/internal/prompts"
	"github.com/spf13/cobra"
)

func newPromptsCmd() *cobra.Command {
	parent := &cobra.Command{Use: "prompts", Short: "题库工具"}
	parent.AddCommand(newPromptsLintCmd())
	return parent
}

func newPromptsLintCmd() *cobra.Command {
	var dir, corpus string
	var fillTokens int
	c := &cobra.Command{
		Use:   "lint",
		Short: "校验题库 YAML 可加载并能正常渲染",
		RunE: func(cmd *cobra.Command, _ []string) error {
			lib, err := prompts.LoadDir(dir)
			if err != nil {
				return fmt.Errorf("load dir: %w", err)
			}
			cor, err := prompts.LoadCorpus(corpus)
			if err != nil {
				return fmt.Errorf("load corpus: %w", err)
			}
			rng := rand.New(rand.NewSource(1))
			for cat := range lib.ByCategory {
				filler := cor.Stuff(rng, fillTokens)
				out, err := lib.Render(rng, []string{cat}, filler)
				if err != nil {
					return fmt.Errorf("render %s: %w", cat, err)
				}
				tokens := prompts.EstimateTokens(out.System + out.User)
				fmt.Printf("[OK] category=%s template=%s tokens≈%d\n", cat, out.TemplateID, tokens)
			}
			return nil
		},
	}
	c.Flags().StringVar(&dir, "dir", "./benchmark/prompts", "题库目录")
	c.Flags().StringVar(&corpus, "corpus", "./benchmark/corpus/chunks.txt", "语料文件")
	c.Flags().IntVar(&fillTokens, "fill-tokens", 5000, "context_filler 目标 token 数")
	return c
}
