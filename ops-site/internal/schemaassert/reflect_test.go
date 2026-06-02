package schemaassert

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/model"
)

var updateGolden = flag.Bool("update", false, "regenerate testdata/spec_*.json golden files")

func TestSpecFromGormModel_Golden(t *testing.T) {
	cases := []struct {
		name   string
		model  interface{}
		golden string
	}{
		{"channels", model.Channel{}, "spec_channels.json"},
		{"tokens", model.Token{}, "spec_tokens.json"},
		{"users", model.User{}, "spec_users.json"},
		{"logs", model.Log{}, "spec_logs.json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := SpecFromGormModel(c.model)
			gotJSON, err := json.MarshalIndent(got, "", "  ")
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			path := filepath.Join("testdata", c.golden)
			if *updateGolden {
				if err := os.WriteFile(path, gotJSON, 0o644); err != nil {
					t.Fatalf("write golden: %v", err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden %s: %v (run with -update to generate)", path, err)
			}
			if string(want) != string(gotJSON) {
				t.Fatalf(
					"spec drift for %s — main station model changed.\n"+
						"want (golden):\n%s\n\ngot (current reflect):\n%s\n\n"+
						"if intentional, regenerate with: go test ./internal/schemaassert/ -update",
					c.name, string(want), string(gotJSON),
				)
			}
		})
	}
}
