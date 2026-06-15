package channel

import (
	"strings"
	"testing"
)

func TestEmbeddedUINonEmpty(t *testing.T) {
	if len(indexHTML) == 0 {
		t.Fatal("indexHTML embed is empty")
	}
	for _, must := range []string{"window", "station", "error_count", "/f/channel/api/list"} {
		if !strings.Contains(string(indexHTML), must) {
			t.Errorf("UI missing %q", must)
		}
	}
}
