package authz

import "testing"

func TestIsWriteMethod(t *testing.T) {
	cases := map[string]bool{
		"GET": false, "HEAD": false, "OPTIONS": false,
		"POST": true, "PUT": true, "DELETE": true, "PATCH": true,
	}
	for m, want := range cases {
		if got := IsWriteMethod(m); got != want {
			t.Fatalf("IsWriteMethod(%q)=%v want %v", m, got, want)
		}
	}
}

func TestAllow(t *testing.T) {
	type c struct {
		level, method string
		want          bool
	}
	for _, tc := range []c{
		{"", "GET", false},          // 无权限
		{"", "POST", false},         // 无权限
		{"read", "GET", true},       // 读权限读操作
		{"read", "POST", false},     // 读权限写操作被拒
		{"write", "GET", true},      // 写权限可读
		{"write", "POST", true},     // 写权限可写
		{"bogus", "GET", false},     // 非法 level
	} {
		if got := Allow(tc.level, tc.method); got != tc.want {
			t.Fatalf("Allow(%q,%q)=%v want %v", tc.level, tc.method, got, tc.want)
		}
	}
}

func TestFeatureIDFromPath(t *testing.T) {
	id, ok := FeatureIDFromPath("/f/channel/api/list")
	if !ok || id != "channel" {
		t.Fatalf("got (%q,%v) want (channel,true)", id, ok)
	}
	if _, ok := FeatureIDFromPath("/api/nav"); ok {
		t.Fatal("非 /f/ 路径应 ok=false")
	}
	if _, ok := FeatureIDFromPath("/f/"); ok {
		t.Fatal("/f/（空 id）应返回 ok=false")
	}
}
