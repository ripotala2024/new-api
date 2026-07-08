// 上游断流探测：直连指定渠道发起流式请求，验证上游是否响应 HTTP/2 RST_STREAM CANCEL。
//
// 用法:
//   go run main.go <渠道名> [normal|abort]
//     normal —— 跑完整个流，打印上游末尾 usage（真实用量）
//     abort  —— 收到 N 个 chunk 后主动断流（发 RST_STREAM CANCEL），默认模式
//
// 渠道与密钥读取自 ../probe_config.json（该文件不入库）。
// 配置文件路径可用环境变量 PROBE_CONFIG 覆盖。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type channelCfg struct {
	URL   string `json:"url"`
	Key   string `json:"key"`
	Model string `json:"model"`
}

type probeConfig struct {
	AbortAfterChunks int                   `json:"abort_after_chunks"`
	Prompt           string                `json:"prompt"`
	Channels         map[string]channelCfg `json:"channels"`
}

func loadConfig() (*probeConfig, error) {
	path := os.Getenv("PROBE_CONFIG")
	if path == "" {
		// 默认取 repro/probe_config.json（相对本文件所在目录的上级）
		path = filepath.Join("..", "probe_config.json")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置 %s 失败: %w（可复制 probe_config.example.json）", path, err)
	}
	var cfg probeConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("解析配置失败: %w", err)
	}
	if cfg.AbortAfterChunks <= 0 {
		cfg.AbortAfterChunks = 3
	}
	return &cfg, nil
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("用法: go run main.go <渠道名> [normal|abort]")
		os.Exit(1)
	}
	name := os.Args[1]
	mode := "abort"
	if len(os.Args) > 2 {
		mode = os.Args[2]
	}

	cfg, err := loadConfig()
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	ch, ok := cfg.Channels[name]
	if !ok {
		names := make([]string, 0, len(cfg.Channels))
		for k := range cfg.Channels {
			names = append(names, k)
		}
		fmt.Printf("未知渠道 %q，可用: %s\n", name, strings.Join(names, ", "))
		os.Exit(1)
	}

	reqBody := map[string]any{
		"model":          ch.Model,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
		"messages":       []map[string]string{{"role": "user", "content": cfg.Prompt}},
	}
	bodyBytes, _ := json.Marshal(reqBody)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr := &http.Transport{ForceAttemptHTTP2: true}
	client := &http.Client{Transport: tr}
	req, _ := http.NewRequestWithContext(ctx, "POST", ch.URL, strings.NewReader(string(bodyBytes)))
	req.Header.Set("Authorization", "Bearer "+ch.Key)
	req.Header.Set("Content-Type", "application/json")

	fmt.Printf("=== 探测渠道 %s (%s) mode=%s ===\n", name, ch.URL, mode)
	t0 := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		fmt.Println("请求失败:", err)
		return
	}
	fmt.Printf("[%s] HTTP %d proto=%s\n", mode, resp.StatusCode, resp.Proto)
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	n := 0
	var usage string
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		if strings.Contains(line, "\"usage\"") {
			usage = line
		}
		n++
		if mode == "abort" && n == cfg.AbortAfterChunks {
			fmt.Printf(">>> 收到%d个chunk t=%.2fs, 主动断流(RST_STREAM CANCEL)\n", n, time.Since(t0).Seconds())
			cancel()
			resp.Body.Close()
			break
		}
	}
	fmt.Printf("[%s] 结束: 收到chunk=%d 用时=%.2fs\n", mode, n, time.Since(t0).Seconds())
	if usage != "" {
		fmt.Printf("[%s] 上游usage行: %s\n", mode, usage)
	}
	time.Sleep(3 * time.Second)
}
