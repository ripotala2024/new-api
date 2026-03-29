package monitor

import (
	"sync"
	"time"
)

type channelWindow struct {
	count     int
	windowEnd time.Time
}

type Escalator struct {
	window    time.Duration
	threshold int
	mu        sync.Mutex
	channels  map[int]*channelWindow
}

func NewEscalator(window time.Duration, threshold int) *Escalator {
	return &Escalator{
		window:    window,
		threshold: threshold,
		channels:  make(map[int]*channelWindow),
	}
}

func (e *Escalator) Check(channelID int, level int) int {
	if level != 2 {
		return level
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	now := time.Now()
	cw, ok := e.channels[channelID]
	if !ok || now.After(cw.windowEnd) {
		e.channels[channelID] = &channelWindow{count: 1, windowEnd: now.Add(e.window)}
		return 2
	}

	cw.count++
	if cw.count >= e.threshold {
		return 1
	}
	return 2
}
