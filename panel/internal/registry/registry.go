package registry

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

type Config struct {
	URL       string
	Username  string
	Password  string
	Namespace string
}

type TagInfo struct {
	Tag      string `json:"tag"`
	Created  string `json:"created"`
	Platform string `json:"platform"`
}

func LoadConfig() (*Config, error) {
	c := &Config{
		URL:       os.Getenv("REGISTRY_URL"),
		Username:  os.Getenv("REGISTRY_USERNAME"),
		Password:  os.Getenv("REGISTRY_PASSWORD"),
		Namespace: os.Getenv("REGISTRY_NAMESPACE"),
	}
	if c.URL == "" || c.Username == "" || c.Password == "" || c.Namespace == "" {
		return nil, fmt.Errorf("missing registry env vars")
	}
	return c, nil
}

// ListTags 调用 Registry V2 API 获取指定镜像的 tag 列表
func (c *Config) ListTags(image string) ([]TagInfo, error) {
	url := fmt.Sprintf("https://%s/v2/%s/%s/tags/list", c.URL, c.Namespace, image)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(c.Username, c.Password)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("registry request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("registry returned %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		Tags []string `json:"tags"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	var tags []TagInfo
	for _, t := range result.Tags {
		tags = append(tags, TagInfo{
			Tag:      t,
			Created:  extractDateFromTag(t),
			Platform: ExtractPlatformFromTag(t),
		})
	}

	// 按 tag 倒序（新版本在前）
	sort.Slice(tags, func(i, j int) bool {
		return tags[i].Tag > tags[j].Tag
	})
	return tags, nil
}

// extractDateFromTag 从 "0.1.0-20260329-arm64" 格式中提取日期部分
func extractDateFromTag(tag string) string {
	parts := strings.Split(tag, "-")
	for _, p := range parts {
		if len(p) == 8 && p >= "20" && p[0] >= '0' && p[0] <= '9' {
			return p[:4] + "-" + p[4:6] + "-" + p[6:8]
		}
	}
	return ""
}

// ExtractPlatformFromTag 从 tag 末尾提取架构标识
// "0.1.0-20260329-arm64" → "arm64", "0.1.0-20260329-amd64" → "amd64"
// 无架构后缀（多平台 manifest）→ "multi"
func ExtractPlatformFromTag(tag string) string {
	knownArch := map[string]bool{"amd64": true, "arm64": true, "arm": true, "s390x": true, "ppc64le": true}
	parts := strings.Split(tag, "-")
	last := parts[len(parts)-1]
	if knownArch[last] {
		return last
	}
	return "multi"
}
