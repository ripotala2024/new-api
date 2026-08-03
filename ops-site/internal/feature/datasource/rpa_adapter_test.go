package datasource

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLookupRPAAdapter_Neko 验证 Neko adapter 已正确注册。
func TestLookupRPAAdapter_Neko(t *testing.T) {
	adapter, ok := lookupRPAAdapter("neko")
	require.True(t, ok, "neko adapter should exist")
	assert.Equal(t, "neko", adapter.Name)
	assert.NotEmpty(t, adapter.Extract, "Extract JS should not be empty")
	assert.False(t, adapter.ReloadBeforeExtract, "Neko is API-based, no reload needed")
}

// TestRPAAdapterNames_ContainsNeko 验证 rpaAdapterNames 包含 neko。
func TestRPAAdapterNames_ContainsNeko(t *testing.T) {
	names := rpaAdapterNames()
	assert.Contains(t, names, "neko", "adapter names should include neko")
}

// TestLookupRPAAdapter_Unknown 验证未知 adapter 返回 false。
func TestLookupRPAAdapter_Unknown(t *testing.T) {
	_, ok := lookupRPAAdapter("nonexistent")
	assert.False(t, ok, "unknown adapter should return false")
}

// TestRPAAdapterNames_NotEmpty 验证至少有一个 adapter 注册。
func TestRPAAdapterNames_NotEmpty(t *testing.T) {
	names := rpaAdapterNames()
	assert.NotEmpty(t, names, "should have at least one adapter")
}
