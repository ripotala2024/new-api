package common

import "sync"

// ResetTraceConfigForTest clears the resolved singleton so a test can observe a
// different environment. Kept in a _test.go file so production code has no
// reset entry point that could re-read env mid-flight.
func ResetTraceConfigForTest() {
	traceConfig = nil
	traceConfigOnce = sync.Once{}
}

// ResetTraceWriterPoolForTest releases the lazily built worker pool so a test can
// observe a pool sized from a different config.
func ResetTraceWriterPoolForTest() {
	if traceWriterPool != nil {
		traceWriterPool.Release()
	}
	traceWriterPool = nil
	traceWriterPoolOnce = sync.Once{}
}
