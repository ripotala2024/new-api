package mirror

import (
	"context"
	"testing"
	"time"
)

// Read and applyWithCoverage both acquire Store.gate. Keep this as a focused
// contract test: the single slot is intentional on the 1 vCPU / 1 GiB
// deployment profile because opening independent DuckDB read and write
// engines would add a second memory and spill budget. If that policy changes,
// this test should be replaced by a test for the shared global budget rather
// than simply increasing the channel capacity.
func TestStoreEngineGateIsSingleSlot(t *testing.T) {
	s := &Store{gate: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if err := s.acquire(ctx); err != nil {
		t.Fatalf("first acquisition: %v", err)
	}
	blocked := make(chan error, 1)
	go func() { blocked <- s.acquire(ctx) }()

	select {
	case err := <-blocked:
		t.Fatalf("second acquisition unexpectedly completed while gate held: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	s.release()
	select {
	case err := <-blocked:
		if err != nil {
			t.Fatalf("second acquisition after release: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("second acquisition did not complete after release")
	}
	s.release()
}

func TestCanceledStoreAcquireDoesNotTakeFreeSlot(t *testing.T) {
 s:=&Store{gate:make(chan struct{},1)}
 ctx,cancel:=context.WithCancel(context.Background())
 cancel()
 for i:=0;i<100;i++{
  if e:=s.acquire(ctx);e!=context.Canceled{t.Fatalf("canceled acquire returned %v",e)}
  if len(s.gate)!=0{t.Fatal("canceled caller consumed engine slot")}
 }
}
