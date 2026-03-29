package monitor

import (
	"testing"
	"time"
)

func TestEscalator_NoUpgrade(t *testing.T) {
	e := NewEscalator(5*time.Minute, 10)
	for i := 0; i < 9; i++ {
		level := e.Check(100, 2)
		if level != 2 {
			t.Errorf("iteration %d: expected 2, got %d", i, level)
		}
	}
}

func TestEscalator_Upgrade(t *testing.T) {
	e := NewEscalator(5*time.Minute, 10)
	for i := 0; i < 9; i++ {
		e.Check(100, 2)
	}
	level := e.Check(100, 2)
	if level != 1 {
		t.Errorf("expected 1 after threshold, got %d", level)
	}
}

func TestEscalator_DifferentChannels(t *testing.T) {
	e := NewEscalator(5*time.Minute, 10)
	for i := 0; i < 5; i++ {
		e.Check(100, 2)
		e.Check(200, 2)
	}
	if level := e.Check(100, 2); level != 2 {
		t.Errorf("channel 100: expected 2, got %d", level)
	}
}

func TestEscalator_OnlyLevel2(t *testing.T) {
	e := NewEscalator(5*time.Minute, 10)
	for i := 0; i < 20; i++ {
		if level := e.Check(100, 1); level != 1 {
			t.Errorf("level 1 should pass through, got %d", level)
		}
		if level := e.Check(100, 3); level != 3 {
			t.Errorf("level 3 should pass through, got %d", level)
		}
	}
}
