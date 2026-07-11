package station

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRegistry_ReloadReplacesSnapshot(t *testing.T) {
	r := New([]Station{{ID: "old", Name: "旧"}}, "old")
	r.Reload([]Station{{ID: "cn", Name: "国内"}, {ID: "us", Name: "国际"}}, "us")
	_, ok := r.Get("old")
	assert.False(t, ok)
	got, ok := r.Get("cn")
	require.True(t, ok)
	assert.Equal(t, "国内", got.Name)
	assert.Equal(t, "us", r.Default().ID)
}

func TestRegistry_ReloadConcurrentSafe(t *testing.T) {
	r := New(nil, "")
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); r.Reload([]Station{{ID: "cn"}}, "cn") }()
		go func() { defer wg.Done(); _ = r.All(); _, _ = r.Get("cn"); _ = r.Default() }()
	}
	wg.Wait()
}
