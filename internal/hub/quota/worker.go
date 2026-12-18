package quota

import "github.com/patrick-1984/ai-minion/internal/ops"

// WorkerIDs uses the random end of a time-ordered Worker ID. In the unlikely
// event of a shared suffix, keep both full IDs available for comparison.
func WorkerIDs(workers []ops.WorkerInfo) map[string]string {
	seen := make(map[string]string)
	ids := make(map[string]string)
	for _, worker := range workers {
		id := worker.ID
		if worker.Pending {
			continue
		}
		suffix := id[max(0, len(id)-8):]
		if other, ok := seen[suffix]; ok && other != id {
			ids[id], ids[other] = id, other
		} else {
			seen[suffix], ids[id] = id, suffix
		}
	}
	return ids
}
