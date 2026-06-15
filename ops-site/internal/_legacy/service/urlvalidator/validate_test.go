package urlvalidator

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeResolver 让测试不打真实 DNS。
type fakeResolver map[string][]net.IP

func (f fakeResolver) LookupIP(_ context.Context, _, host string) ([]net.IP, error) {
	if ips, ok := f[host]; ok {
		return ips, nil
	}
	return nil, errors.New("no such host: " + host)
}

func withResolver(t *testing.T, r resolver) {
	t.Helper()
	prev := defaultResolver
	defaultResolver = r
	t.Cleanup(func() { defaultResolver = prev })
}

func TestValidate_BasicSchemeAndHost(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		wantErr error
	}{
		{"empty", "", ErrEmpty},
		{"only spaces", "   ", ErrEmpty},
		{"no scheme", "example.com/path", ErrBadScheme},
		{"ftp scheme", "ftp://example.com", ErrBadScheme},
		{"javascript", "javascript:alert(1)", ErrBadScheme},
		{"empty host", "https:///path", ErrEmptyHost},
	}
	withResolver(t, fakeResolver{"example.com": {net.ParseIP("93.184.216.34")}})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(context.Background(), tc.input, ModeProd)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Validate(%q) err=%v, want=%v", tc.input, err, tc.wantErr)
			}
		})
	}
}

// TestValidate_ProdRejectsBlockedIPs 9 个 IP 段每段一例。
func TestValidate_ProdRejectsBlockedIPs(t *testing.T) {
	withResolver(t, fakeResolver{})
	cases := []struct {
		name string
		url  string
	}{
		{"loopback v4", "http://127.0.0.1/"},
		{"loopback v6", "http://[::1]/"},
		{"rfc1918 10", "http://10.0.0.1/"},
		{"rfc1918 172.16", "http://172.16.0.1/"},
		{"rfc1918 192.168", "http://192.168.1.1/"},
		{"link-local v4", "http://169.254.10.1/"},
		{"metadata aws", "http://169.254.169.254/latest/meta-data/"},
		{"link-local v6", "http://[fe80::1]/"},
		{"unique local v6", "http://[fc00::1]/"},
		{"multicast", "http://224.0.0.1/"},
		{"unspecified", "http://0.0.0.0/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(context.Background(), tc.url, ModeProd)
			if !errors.Is(err, ErrPrivateIP) {
				t.Fatalf("Validate(%q, prod) err=%v, want ErrPrivateIP", tc.url, err)
			}
		})
	}
}

// TestValidate_DevAllowsPrivateButBlocksMetadata dev 模式只拒元数据。
func TestValidate_DevAllowsPrivateButBlocksMetadata(t *testing.T) {
	withResolver(t, fakeResolver{})
	t.Run("dev allows loopback", func(t *testing.T) {
		if err := Validate(context.Background(), "http://127.0.0.1/", ModeDev); err != nil {
			t.Fatalf("dev Validate(127.0.0.1) err=%v, want nil", err)
		}
	})
	t.Run("dev allows rfc1918", func(t *testing.T) {
		if err := Validate(context.Background(), "http://192.168.1.1/", ModeDev); err != nil {
			t.Fatalf("dev Validate(192.168.1.1) err=%v, want nil", err)
		}
	})
	t.Run("dev still blocks metadata v4", func(t *testing.T) {
		err := Validate(context.Background(), "http://169.254.169.254/", ModeDev)
		if !errors.Is(err, ErrPrivateIP) {
			t.Fatalf("dev Validate(metadata) err=%v, want ErrPrivateIP", err)
		}
	})
	t.Run("dev still blocks metadata v6", func(t *testing.T) {
		err := Validate(context.Background(), "http://[fd00:ec2::254]/", ModeDev)
		if !errors.Is(err, ErrPrivateIP) {
			t.Fatalf("dev Validate(imdsv6) err=%v, want ErrPrivateIP", err)
		}
	})
}

// TestValidate_DNSRebindingBlocked 域名解析到内网 IP 必须拒绝。
func TestValidate_DNSRebindingBlocked(t *testing.T) {
	withResolver(t, fakeResolver{
		"sneaky.example.com": {net.ParseIP("127.0.0.1")},
	})
	err := Validate(context.Background(), "http://sneaky.example.com/", ModeProd)
	if !errors.Is(err, ErrPrivateIP) {
		t.Fatalf("err=%v, want ErrPrivateIP", err)
	}
}

func TestValidate_DNSResolveError(t *testing.T) {
	withResolver(t, fakeResolver{})
	err := Validate(context.Background(), "http://does-not-exist.invalid/", ModeProd)
	if !errors.Is(err, ErrDNSResolve) {
		t.Fatalf("err=%v, want ErrDNSResolve", err)
	}
}

func TestValidate_PublicIPAccepted(t *testing.T) {
	withResolver(t, fakeResolver{
		"example.com": {net.ParseIP("93.184.216.34")},
	})
	if err := Validate(context.Background(), "https://example.com/path", ModeProd); err != nil {
		t.Fatalf("Validate(public) err=%v, want nil", err)
	}
}

// TestSafeRedirectChecker_BlocksRebinding mock 一个 server 发 302 -> 127.0.0.1，client 必须拒。
func TestSafeRedirectChecker_BlocksRebinding(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:9/", http.StatusFound)
	}))
	defer target.Close()

	client := &http.Client{CheckRedirect: SafeRedirectChecker(ModeProd)}
	resp, err := client.Get(target.URL)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected redirect to be blocked, got nil err")
	}
	if !strings.Contains(err.Error(), "private/loopback/link-local/metadata IP") {
		t.Fatalf("err=%v, want SSRF reject", err)
	}
}
