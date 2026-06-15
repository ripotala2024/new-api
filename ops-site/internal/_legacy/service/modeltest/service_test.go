package modeltest

import (
	"testing"
	"time"
)

func TestNew_DefaultsApplied(t *testing.T) {
	svc := New(Deps{})
	si, ok := svc.(*serviceImpl)
	if !ok {
		t.Fatalf("type assertion fail")
	}
	if si.d.Timeout != 30*time.Second {
		t.Fatalf("default Timeout: got %v", si.d.Timeout)
	}
	if si.d.Concurrency != 2 {
		t.Fatalf("default Concurrency: got %d", si.d.Concurrency)
	}
}

func TestNew_RespectsCustomValues(t *testing.T) {
	svc := New(Deps{Timeout: 5 * time.Second, Concurrency: 8})
	si := svc.(*serviceImpl)
	if si.d.Timeout != 5*time.Second || si.d.Concurrency != 8 {
		t.Fatalf("custom values not respected: %+v", si.d)
	}
}
