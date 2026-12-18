package ops

import "reflect"

// OpHarnessUpdates is sent only by the Hub's scheduler to the same
// authenticated Worker. It carries the Hub's per-Worker switch for the
// scheduled harness updates and returns the Worker's local record of them.
// The Worker runs the vendor updaters on its own schedule; this call starts
// no update and names no command, path or version.
const OpHarnessUpdates = "harness_updates"

// OpWorkerHarnessUpdatesSet turns the scheduled harness updates of one Worker
// on (the default) or off on the Hub. The Hub tells the Worker on its next
// synchronization; the Worker's local switch still wins.
const OpWorkerHarnessUpdatesSet = "worker_harness_updates_set"

// Outcomes of one scheduled harness update check.
const (
	HarnessUpdateUpdated      = "updated"       // the vendor updater installed a newer version
	HarnessUpdateCurrent      = "current"       // the vendor updater found nothing newer
	HarnessUpdateFailed       = "failed"        // the vendor updater exited with an error
	HarnessUpdateTimeout      = "timeout"       // the vendor updater did not finish in time
	HarnessUpdateCanceled     = "canceled"      // the Worker stopped the run (shutdown)
	HarnessUpdateNotStarted   = "not_started"   // the vendor updater could not be started
	HarnessUpdateUnverified   = "unverified"    // the updater finished but the result could not be verified
	HarnessUpdateSkipped      = "skipped"       // the installation is not one the Worker may update
	HarnessUpdateNotInstalled = "not_installed" // no installation of the harness was found
)

// Reasons of a skipped installation.
const (
	HarnessUpdateDetailManaged     = "managed"           // the host or a policy manages updates
	HarnessUpdateDetailProtected   = "protected"         // another user or root owns it
	HarnessUpdateDetailLayout      = "installer_layout"  // the launcher is not a standard one the Worker verified
	HarnessUpdateDetailServer      = "background_server" // a managed background server would be restarted
	HarnessUpdateDetailUnsupported = "unsupported"       // the harness has no unattended updater
	HarnessUpdateDetailPinned      = "pinned"            // the installation is pinned to a version
)

// HarnessUpdatesArgs are the arguments of harness_updates.
type HarnessUpdatesArgs struct {
	WorkerID string `json:"worker_id"`
	// HubEnabled is the Hub's switch for this Worker. Off stops the
	// scheduled checks until the Hub sends on again.
	HubEnabled bool `json:"hub_enabled"`
}

// Validate checks the Worker id.
func (a HarnessUpdatesArgs) Validate() error {
	if !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	return nil
}

// HarnessUpdateState is the last scheduled check of one harness. It holds no
// path, command, output or session content.
type HarnessUpdateState struct {
	Name string `json:"name"`
	// Install is the installation kind: standalone, npm or native.
	Install string `json:"install,omitempty"`
	// Installed is the version on disk after the check.
	Installed string `json:"installed,omitempty"`
	// Previous is the version before the check, set when it changed.
	Previous string `json:"previous,omitempty"`
	Outcome  string `json:"outcome"`
	Detail   string `json:"detail,omitempty"`
	// ExitCode is the updater's exit status of a failed check.
	ExitCode  int    `json:"exit_code,omitempty"`
	CheckedAt *int64 `json:"checked_at,omitempty"`
	// UpdatedAt is the time of the last check that installed a new version.
	UpdatedAt *int64 `json:"updated_at,omitempty"`
}

// HarnessUpdatesResult is the Worker's record of its scheduled updates.
type HarnessUpdatesResult struct {
	// Enabled is the effective switch: local and Hub both on.
	Enabled      bool  `json:"enabled"`
	LocalEnabled bool  `json:"local_enabled"`
	HubEnabled   bool  `json:"hub_enabled"`
	IntervalSecs int64 `json:"interval_seconds"`
	// NextCheckAt is the planned time of the next check, absent when off.
	NextCheckAt *int64               `json:"next_check_at,omitempty"`
	Harnesses   []HarnessUpdateState `json:"harnesses"`
}

// HarnessUpdateNames are the harnesses the scheduled updates know. A name
// outside this list is refused in a result.
var HarnessUpdateNames = []string{"claude", "codex", "antigravity"}

// Validate checks the closed vocabularies and the versions.
func (r HarnessUpdatesResult) Validate() error {
	if len(r.Harnesses) > len(HarnessUpdateNames) || r.IntervalSecs < 0 {
		return invalid("harnesses", "too many harnesses")
	}
	if r.Enabled != (r.LocalEnabled && r.HubEnabled) {
		return invalid("enabled", "must be the local and the Hub switch together")
	}
	seen := map[string]bool{}
	for _, h := range r.Harnesses {
		known := false
		for _, n := range HarnessUpdateNames {
			known = known || n == h.Name
		}
		if !known || seen[h.Name] {
			return invalid("name", "unknown or repeated harness")
		}
		seen[h.Name] = true
		switch h.Install {
		case "", "standalone", "npm", "native":
		default:
			return invalid("install", "unknown installation kind")
		}
		if h.Installed != "" && !harnessVersion.MatchString(h.Installed) || h.Previous != "" && !harnessVersion.MatchString(h.Previous) {
			return invalid("version", "invalid stable version")
		}
		if h.ExitCode < 0 || h.ExitCode > 255 {
			return invalid("exit_code", "out of range")
		}
		switch h.Outcome {
		case HarnessUpdateUpdated, HarnessUpdateCurrent, HarnessUpdateFailed, HarnessUpdateTimeout,
			HarnessUpdateUnverified, HarnessUpdateNotInstalled:
			if h.Detail != "" {
				return invalid("detail", "only a skipped installation has a reason")
			}
		case HarnessUpdateSkipped:
			switch h.Detail {
			case HarnessUpdateDetailManaged, HarnessUpdateDetailProtected, HarnessUpdateDetailLayout,
				HarnessUpdateDetailServer, HarnessUpdateDetailUnsupported, HarnessUpdateDetailPinned:
			default:
				return invalid("detail", "unknown skip reason")
			}
		default:
			return invalid("outcome", "unknown outcome")
		}
	}
	return nil
}

// WorkerHarnessUpdatesSetArgs are the arguments of worker_harness_updates_set.
type WorkerHarnessUpdatesSetArgs struct {
	WriteArgs
	WorkerID string `json:"worker_id"`
	Enabled  bool   `json:"enabled"`
}

// Validate checks the request id and the Worker id.
func (a WorkerHarnessUpdatesSetArgs) Validate() error {
	if err := a.WriteArgs.Validate(); err != nil {
		return err
	}
	if !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	return nil
}

func init() {
	Register(Op{Name: OpHarnessUpdates, Summary: "Synchronize the Hub's switch for scheduled harness updates and read the Worker's record of them.",
		Scope: ScopeWorker, Actions: MustActionSet(ActionOperate), Mutates: true, SchedulerOnly: true,
		Args: reflect.TypeFor[HarnessUpdatesArgs](), Result: reflect.TypeFor[HarnessUpdatesResult]()})
	Register(Op{
		Name:    OpWorkerHarnessUpdatesSet,
		Summary: "Turn the scheduled vendor updates of Claude Code and Codex on one Worker on (the default) or off. The Worker's owner or an administrator. The Worker's local switch still wins.",
		Scope:   ScopeHub, Actions: MustActionSet(ActionOperate, ActionManage), Write: true,
		Guards: []Guard{guardWorkerKnown},
		Args:   reflect.TypeFor[WorkerHarnessUpdatesSetArgs](), Result: reflect.TypeFor[WriteResult](),
	})
}
