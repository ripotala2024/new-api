package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateTagRename(t *testing.T) {
	tests := []struct {
		name    string
		oldName string
		newName string
		wantErr bool
	}{
		{"normal", "tagA", "tagX", false},
		{"empty old", "", "tagX", true},
		{"empty new", "tagA", "", true},
		{"same", "tagA", "tagA", true},
		{"reserved old", "default", "tagX", true},
		{"reserved new", "tagA", "default", true},
		{"too long", "tagA", string(make([]byte, 65)), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateTagRename(tt.oldName, tt.newName)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
