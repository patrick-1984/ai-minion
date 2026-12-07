package config

import (
	"fmt"
	"strconv"
	"strings"
)

// KeyWorkerAutoRemoveOfflineDays is the automatic removal of Workers that
// stay offline (epic E9, P13): the Hub removes a Worker that has not been
// connected for more than this many days, counted only while the Hub runs, as
// if it was removed by hand. 0, the default, is off.
const KeyWorkerAutoRemoveOfflineDays = "worker_auto_remove_offline_days"

func init() { declareHubAutoRemove(Default) }

func declareHubAutoRemove(r *Registry) {
	r.Declare(Setting{Key: KeyWorkerAutoRemoveOfflineDays, Scope: ScopeHub, Default: "0",
		Help: "Remove a Worker for good once it has been offline for more than this many days (0 = never). " +
			"It is removed like a Worker removed by hand: when it comes back it is told so and must be reset and enrolled again. " +
			"Time during which the Hub itself does not run is not counted"})
}

// ParseWorkerAutoRemoveOfflineDays parses worker_auto_remove_offline_days: a
// whole number of days from 0; 0 means off.
func ParseWorkerAutoRemoveOfflineDays(v string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("config: %s must be a whole number of days from 0 (0 = off)", KeyWorkerAutoRemoveOfflineDays)
	}
	return n, nil
}
