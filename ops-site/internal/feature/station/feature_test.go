package station

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFeature_Identity(t *testing.T) {
	f := NewFeature()
	assert.Equal(t, "station", f.ID())
	assert.Equal(t, "数据源站点", f.Title())
	assert.NotEmpty(t, f.Migrations()) // 复用 stationstore.Migrations
}
