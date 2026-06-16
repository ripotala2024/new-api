package prompts

import (
	"bytes"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"strings"
	"text/template"

	"gopkg.in/yaml.v3"
)

type Template struct {
	ID        string              `yaml:"id"`
	System    string              `yaml:"system"`
	User      string              `yaml:"user"`
	Variables map[string][]string `yaml:"variables"`
}

type CategoryFile struct {
	Category    string     `yaml:"category"`
	Description string     `yaml:"description"`
	Templates   []Template `yaml:"templates"`
}

type Library struct {
	ByCategory map[string]*CategoryFile
}

type Rendered struct {
	Category   string
	TemplateID string
	System     string
	User       string
}

func LoadDir(dir string) (*Library, error) {
	return LoadFS(os.DirFS(dir), ".")
}

// LoadFS 从任意 fs.FS 的 dir 子目录加载题库 yaml（embed 与磁盘共用此入口）。
func LoadFS(fsys fs.FS, dir string) (*Library, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("read dir: %w", err)
	}
	lib := &Library{ByCategory: map[string]*CategoryFile{}}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		p := e.Name()
		if dir != "." && dir != "" {
			p = dir + "/" + e.Name()
		}
		raw, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, err
		}
		var f CategoryFile
		if err := yaml.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if f.Category == "" || len(f.Templates) == 0 {
			return nil, fmt.Errorf("%s: empty category or no templates", e.Name())
		}
		lib.ByCategory[f.Category] = &f
	}
	return lib, nil
}

// Render 随机抽 category 与 template，填充普通占位符（context_filler 由调用方在 Stuff 阶段处理）。
func (l *Library) Render(rng *rand.Rand, allowed []string, contextFiller string) (*Rendered, error) {
	if len(allowed) == 0 {
		return nil, fmt.Errorf("allowed categories empty")
	}
	cat := allowed[rng.Intn(len(allowed))]
	cf, ok := l.ByCategory[cat]
	if !ok {
		return nil, fmt.Errorf("category %q not loaded", cat)
	}
	tpl := cf.Templates[rng.Intn(len(cf.Templates))]
	vars := map[string]string{"context_filler": contextFiller}
	for k, v := range tpl.Variables {
		if len(v) == 0 {
			continue
		}
		vars[k] = v[rng.Intn(len(v))]
	}
	sys, err := exec(tpl.System, vars)
	if err != nil {
		return nil, fmt.Errorf("system: %w", err)
	}
	usr, err := exec(tpl.User, vars)
	if err != nil {
		return nil, fmt.Errorf("user: %w", err)
	}
	return &Rendered{Category: cat, TemplateID: tpl.ID, System: sys, User: usr}, nil
}

func exec(s string, vars map[string]string) (string, error) {
	t, err := template.New("p").Option("missingkey=error").Parse(s)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, vars); err != nil {
		return "", err
	}
	return buf.String(), nil
}
