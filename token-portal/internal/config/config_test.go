package config

import (
	"os"
	"testing"
)

func TestParseStations(t *testing.T) {
	t.Run("多站点换行分隔，uid 可省略", func(t *testing.T) {
		got, err := parseStations(`
			zy|智源业务站|https://zyapi.example.com/|sk-aaa|7
			# 注释行应被忽略
			cn|国内站|https://api.example.net|sk-bbb
		`)
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("站点数 = %d，want 2", len(got))
		}

		if got[0].ID != "zy" || got[0].Name != "智源业务站" || got[0].SK != "sk-aaa" {
			t.Errorf("首站字段错: %+v", got[0])
		}
		// base_url 末尾斜杠必须去掉，否则拼路径出现双斜杠。
		if got[0].BaseURL != "https://zyapi.example.com" {
			t.Errorf("base_url = %q，want 无末尾斜杠", got[0].BaseURL)
		}
		if got[0].UID != 7 {
			t.Errorf("uid = %d，want 7", got[0].UID)
		}
		// uid 省略时必须落到 1，否则主站 New-Api-User 头会带 0 导致鉴权失败。
		if got[1].UID != 1 {
			t.Errorf("省略 uid 时 = %d，want 缺省 1", got[1].UID)
		}
	})

	t.Run("分号与换行等价", func(t *testing.T) {
		got, err := parseStations(`a|A|https://a.example.com|sk-a;b|B|https://b.example.com|sk-b`)
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("站点数 = %d，want 2", len(got))
		}
	})

	t.Run("拒绝非法输入", func(t *testing.T) {
		cases := map[string]string{
			"字段不足":       `zy|智源|https://zyapi.example.com`,
			"缺 base_url 协议": `zy|智源|zyapi.example.com|sk-a`,
			"id 重复":       "a|A|https://a.example.com|sk-a\na|A2|https://a2.example.com|sk-b",
			"uid 非整数":     `zy|智源|https://zyapi.example.com|sk-a|abc`,
			"sk 为空":       `zy|智源|https://zyapi.example.com|`,
			"全是注释":        "# nothing here",
		}
		for name, raw := range cases {
			if _, err := parseStations(raw); err == nil {
				t.Errorf("%s：期望报错，实际通过", name)
			}
		}
	})
}

func TestParseServices(t *testing.T) {
	t.Run("多服务与可选 icon", func(t *testing.T) {
		got, err := parseServices(`
			image-mcp|生图服务|https://image.example.com/|
			web-mcp|联网服务|https://web.example.com|global
			# ignore
		`)
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("len=%d want 2", len(got))
		}
		if got[0].ID != "image-mcp" || got[0].URL != "https://image.example.com" {
			t.Errorf("首项: %+v", got[0])
		}
		if got[1].Icon != "global" {
			t.Errorf("icon=%q", got[1].Icon)
		}
	})

	t.Run("空配置合法", func(t *testing.T) {
		got, err := parseServices("")
		if err != nil || len(got) != 0 {
			t.Fatalf("got=%v err=%v", got, err)
		}
	})

	t.Run("拒绝非法", func(t *testing.T) {
		cases := []string{
			`bad|无协议|ftp://x`,
			`bad|js|javascript:alert(1)`,
			`a|A|https://a.com
a|A2|https://a2.com`,
			`|无id|https://a.com`,
			`only|two`,
		}
		for _, raw := range cases {
			if _, err := parseServices(raw); err == nil {
				t.Errorf("期望失败: %q", raw)
			}
		}
	})
}

func TestLoadBrandDefaults(t *testing.T) {
	// 清掉可能污染的 brand env
	keys := []string{
		"TP_BRAND_COMPANY", "TP_BRAND_SHORT", "TP_BRAND_PRODUCT",
		"TP_BRAND_TAGLINE", "TP_BRAND_HERO_TITLE", "TP_BRAND_HERO_SUBTITLE",
		"TP_BRAND_COPYRIGHT", "TP_BRAND_FAQ_URL",
	}
	for _, k := range keys {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
	b := loadBrand()
	if b.Company != defaultBrand.Company {
		t.Errorf("company = %q", b.Company)
	}
	if b.Product != defaultBrand.Product {
		t.Errorf("product = %q", b.Product)
	}
	// copyright 未设时应回落 company
	if b.Copyright != b.Company {
		t.Errorf("copyright = %q，want company %q", b.Copyright, b.Company)
	}
	if b.FaqURL != defaultBrand.FaqURL {
		t.Errorf("faq_url = %q，want %q", b.FaqURL, defaultBrand.FaqURL)
	}
}

func TestLoadBrandOverrides(t *testing.T) {
	t.Setenv("TP_BRAND_COMPANY", "智源业务站")
	t.Setenv("TP_BRAND_SHORT", "智源")
	t.Setenv("TP_BRAND_PRODUCT", "智源令牌中心")
	t.Setenv("TP_BRAND_TAGLINE", "登录后使用配套服务")
	// 字面量 \n：与 docker-compose 单行 env 写法一致
	t.Setenv("TP_BRAND_HERO_TITLE", `业务配套\n服务门户`)
	t.Setenv("TP_BRAND_HERO_SUBTITLE", "副文案")
	t.Setenv("TP_BRAND_COPYRIGHT", "智源科技有限公司")
	t.Setenv("TP_BRAND_FAQ_URL", "https://custom-faq.example.com/faq.html")

	b := loadBrand()
	if b.Company != "智源业务站" || b.Short != "智源" || b.Product != "智源令牌中心" {
		t.Fatalf("基本字段: %+v", b)
	}
	if b.HeroTitle != "业务配套\n服务门户" {
		t.Errorf("hero_title 未解析 \\n: %q", b.HeroTitle)
	}
	if b.Copyright != "智源科技有限公司" {
		t.Errorf("copyright = %q", b.Copyright)
	}
	if b.Tagline != "登录后使用配套服务" || b.HeroSubtitle != "副文案" {
		t.Errorf("tagline/subtitle: %+v", b)
	}
	if b.FaqURL != "https://custom-faq.example.com/faq.html" {
		t.Errorf("faq_url = %q", b.FaqURL)
	}
}
