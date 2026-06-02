package sqlexecclient

import (
	"testing"
	"time"
)

type testStruct struct {
	ID   int    `gorm:"column:id"`
	Name string `gorm:"column:name"`
}

func TestScanRows_TypeMismatch(t *testing.T) {
	result := &QueryResult{
		Columns: []string{"id", "name"},
		Rows: [][]interface{}{
			{float64(1), "test"}, // JSON 数字默认是 float64
		},
		RowCount:  1,
		Truncated: false,
	}

	var dest []testStruct
	truncated, err := ScanRows(result, &dest)

	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if truncated {
		t.Errorf("expected truncated=false, got true")
	}
	if len(dest) != 1 {
		t.Fatalf("expected 1 row, got %d", len(dest))
	}
	if dest[0].ID != 1 || dest[0].Name != "test" {
		t.Errorf("expected {ID:1, Name:test}, got %+v", dest[0])
	}
}

func TestScanRows_TruncatedTrue(t *testing.T) {
	result := &QueryResult{
		Columns:   []string{"id", "name"},
		Rows:      [][]interface{}{{float64(1), "test"}},
		Truncated: true, // 截断标志
	}

	var dest []testStruct
	truncated, err := ScanRows(result, &dest)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !truncated {
		t.Errorf("expected truncated=true, got false")
	}
}

type testStructWithPointers struct {
	ID   int     `gorm:"column:id"`
	Name *string `gorm:"column:name"`
}

func TestScanRows_PointerFieldWithNil(t *testing.T) {
	result := &QueryResult{
		Columns: []string{"id", "name"},
		Rows: [][]interface{}{
			{float64(1), nil}, // name 为 nil
		},
	}

	var dest []testStructWithPointers
	_, err := ScanRows(result, &dest)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dest[0].Name != nil {
		t.Errorf("expected Name=nil, got %v", dest[0].Name)
	}
}

type testStructWithTime struct {
	ID        int       `gorm:"column:id"`
	CreatedAt time.Time `gorm:"column:created_at"`
}

func TestScanRows_TimeField(t *testing.T) {
	result := &QueryResult{
		Columns: []string{"id", "created_at"},
		Rows: [][]interface{}{
			{float64(1), "2026-06-02 12:34:56"},
		},
	}

	var dest []testStructWithTime
	_, err := ScanRows(result, &dest)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := time.Date(2026, 6, 2, 12, 34, 56, 0, time.UTC)
	if !dest[0].CreatedAt.Equal(expected) {
		t.Errorf("expected %v, got %v", expected, dest[0].CreatedAt)
	}
}

// func TestLoadTemplates(t *testing.T) {
// 	templates, err := LoadTemplates()
// 	if err != nil {
// 		t.Fatalf("LoadTemplates failed: %v", err)
// 	}
// 	if len(templates) != 6 {
// 		t.Errorf("expected 6 templates, got %d", len(templates))
// 	}
// }
