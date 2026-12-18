package config

// KeyHarnessUpdates is the local switch of the scheduled vendor updates of
// the Claude Code and Codex installations of the Worker's own user. off is
// the local veto: the Hub's switch cannot turn it on.
const KeyHarnessUpdates = "harness_updates"

func init() { declareHarnessUpdates(Default) }

func declareHarnessUpdates(r *Registry) {
	r.Declare(Setting{
		Key:     KeyHarnessUpdates,
		Scope:   ScopeWorker,
		Help:    "Keep this user's Claude Code and Codex installations current with the vendors' own updaters, checked every 6 hours: on or off (the local veto)",
		Default: "on",
		Choices: []string{"on", "off"},
	})
}
