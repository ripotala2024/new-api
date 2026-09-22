package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestExtractClientInfo(t *testing.T) {
	tests := []struct {
		name       string
		userAgent  string
		headers    map[string]string
		wantName   string
		wantVer    string
		wantSDKVer string
		wantUA     string
		wantHeader bool
	}{
		{
			name:      "Claude CLI with real headers",
			userAgent: "claude-cli/2.1.266 (external, cli)",
			headers: map[string]string{
				"X-Stainless-Package-Version": "0.112.1",
				"X-App":                        "cli",
				"X-Stainless-Runtime":          "node",
			},
			wantName:   "claude-cli",
			wantVer:    "2.1.266",
			wantSDKVer: "0.112.1",
			wantUA:     "claude-cli/2.1.266 (external, cli)",
			wantHeader: true,
		},
		{
			name:      "Anthropic SDK without X-App",
			userAgent: "anthropic-sdk-python/0.18.0",
			headers: map[string]string{
				"X-Stainless-Package-Version": "0.18.0",
				"X-Stainless-Runtime":          "python",
			},
			wantName:   "anthropic-sdk-python",
			wantVer:    "0.18.0",
			wantSDKVer: "0.18.0",
			wantUA:     "anthropic-sdk-python/0.18.0",
			wantHeader: true,
		},
		{
			name:      "Codex CLI",
			userAgent: "codex-cli/1.5.2",
			headers: map[string]string{
				"Originator": "codex",
				"Session_id": "abc123",
			},
			wantName:   "codex-cli",
			wantVer:    "1.5.2",
			wantUA:     "codex-cli/1.5.2",
			wantHeader: true,
		},
		{
			name:       "Browser Chrome",
			userAgent:  "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0.0.0",
			headers:    nil,
			wantName:   "browser",
			wantVer:    "",
			wantUA:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0.0.0",
			wantHeader: false,
		},
		{
			name:       "Generic SDK",
			userAgent:  "my-custom-client/2.1.0",
			headers:    nil,
			wantName:   "my-custom-client",
			wantVer:    "2.1.0",
			wantUA:     "my-custom-client/2.1.0",
			wantHeader: false,
		},
		{
			name:       "OpenAI Python SDK",
			userAgent:  "OpenAI/Python 1.55.0",
			headers:    nil,
			wantName:   "openai-python",
			wantVer:    "1.55.0",
			wantUA:     "OpenAI/Python 1.55.0",
			wantHeader: false,
		},
		{
			name:      "Generic HTTP client with X-App overriding name",
			userAgent: "python-requests/2.31.0",
			headers: map[string]string{
				"X-App": "Cherry-Studio",
			},
			wantName:   "cherry-studio",
			wantVer:    "2.31.0",
			wantUA:     "python-requests/2.31.0",
			wantHeader: true,
		},
		{
			name:       "SDK with v prefix in version",
			userAgent:  "my-tool/v1.0.4",
			headers:    nil,
			wantName:   "my-tool",
			wantVer:    "1.0.4",
			wantUA:     "my-tool/v1.0.4",
			wantHeader: false,
		},
		{
			name:       "Empty UA",
			userAgent:  "",
			headers:    nil,
			wantName:   "",
			wantVer:    "",
			wantUA:     "",
			wantHeader: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ExtractClientInfo(tt.userAgent, tt.headers)

			if tt.wantUA != "" {
				assert.Equal(t, tt.wantUA, got["user_agent"], "user_agent mismatch")
			} else {
				assert.NotContains(t, got, "user_agent", "should not have user_agent")
			}

			if tt.wantName != "" {
				assert.Equal(t, tt.wantName, got["client_name"], "client_name mismatch")
			}

			if tt.wantVer != "" {
				assert.Equal(t, tt.wantVer, got["client_version"], "client_version mismatch")
			}

			if tt.wantSDKVer != "" {
				assert.Equal(t, tt.wantSDKVer, got["sdk_version"], "sdk_version mismatch")
			}

			if tt.wantHeader {
				assert.Contains(t, got, "client_headers", "should have client_headers")
			} else if tt.headers != nil {
				assert.NotContains(t, got, "client_headers", "should not have client_headers when none match")
			}
		})
	}
}

func TestParseClientFromUA(t *testing.T) {
	tests := []struct {
		ua          string
		wantName    string
		wantVersion string
	}{
		{"claude-cli/2.1.266 (external, cli)", "claude-cli", "2.1.266"},
		{"claude-cli/2.1.266-beta.1", "claude-cli", "2.1.266-beta.1"},
		{"anthropic-sdk-typescript/0.27.3", "anthropic-sdk-typescript", "0.27.3"},
		{"codex-cli/1.5.2", "codex-cli", "1.5.2"},
		{"OpenAI/Python 1.55.0", "openai-python", "1.55.0"},
		{"OpenAI/NodeJS 4.28.0", "openai-nodejs", "4.28.0"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0.0.0 Safari/537.36", "browser", ""},
		{"Mozilla/5.0 Chrome/120.0", "browser", ""},
		{"curl/7.68.0", "curl", "7.68.0"},
		{"my-tool/v1.0.4", "my-tool", "1.0.4"},
		{"", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.ua, func(t *testing.T) {
			gotName, gotVer := parseClientFromUA(tt.ua)
			assert.Equal(t, tt.wantName, gotName, "name mismatch")
			assert.Equal(t, tt.wantVersion, gotVer, "version mismatch")
		})
	}
}
