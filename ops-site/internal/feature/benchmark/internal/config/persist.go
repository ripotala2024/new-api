package config

import (
	"bytes"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Persist 原子地把 cfg 写回 path：先写到 path+".tmp" 再 os.Rename。
// 调用方负责并发同步；本函数不持锁。
// 注意：使用 yaml.Marshal 全量序列化，会丢失原文件的注释和空行排版；
// 后处理仅在每个 "- name:" 模型块前插入空行，让输出更易读。
func Persist(path string, cfg *Config) error {
	if path == "" {
		return fmt.Errorf("persist: empty path")
	}
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	pretty := prettify(raw)

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, pretty, 0o644); err != nil {
		return fmt.Errorf("write tmp: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// prettify 在 marshal 输出里给每个模型块前插一个空行，便于人读。
func prettify(in []byte) []byte {
	var out bytes.Buffer
	lines := bytes.Split(in, []byte("\n"))
	for i, ln := range lines {
		if i > 0 && bytes.HasPrefix(ln, []byte("    - name:")) {
			out.WriteByte('\n')
		}
		out.Write(ln)
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	return out.Bytes()
}
