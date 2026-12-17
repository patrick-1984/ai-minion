package desktop

import (
	"context"
	"runtime/metrics"
	"time"
)

// The process limit in the child environment guides the Go collector.
// Independently stop a decoder under sustained memory pressure, including
// allocations outside the retained graphics budget. This is a sampled
// backstop, not an operating-system resource limit.
func watchDecoderMemory(ctx context.Context, stop context.CancelFunc) {
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	usage := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	for {
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
			metrics.Read(usage)
			if usage[0].Value.Uint64() > (448<<20)+usage[1].Value.Uint64() {
				stop()
				return
			}
		}
	}
}
