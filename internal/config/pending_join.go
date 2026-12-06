package config

import "strings"

// pendingJoinKey is transaction metadata in config.json. It is deliberately
// outside the settings registry: a flag or the environment must not set it.
const pendingJoinKey = "_pending_join"

// SetPendingJoin tracks a configure-only join until its Hub settings are saved.
// Only the public Hub URL and fingerprint are kept here.
func (f *ConfigFile) SetPendingJoin(server, fingerprint string) {
	f.Set(pendingJoinKey, fingerprint+"\n"+server)
}

// ClearPendingJoin cancels recovery and reports whether there was a marker.
func (f *ConfigFile) ClearPendingJoin() bool {
	_, set, _ := f.Lookup(pendingJoinKey)
	f.Delete(pendingJoinKey)
	return set
}

// PendingJoin reads the join marker when no server was explicitly set. An
// explicitly empty server keeps a Worker in Solo mode.
func PendingJoin(res *Resolver) (server, fingerprint string, ok bool) {
	if res == nil || res.File == nil {
		return "", "", false
	}
	set, err := res.Resolve(KeyServer)
	if err != nil || set.Source != SourceDefault {
		return "", "", false
	}
	marker, ok, err := res.File.Lookup(pendingJoinKey)
	if !ok || err != nil {
		return "", "", false
	}
	fingerprint, server, ok = strings.Cut(marker, "\n")
	return server, fingerprint, ok && server != "" && fingerprint != ""
}

// LegacyJoinEnv reports whether no server is set (absent, or saved empty in
// the config file, as a container of an earlier release could save it) and
// the environment still names a join token (MINION_JOIN or
// MINION_JOIN_FILE): a Worker in a container of an earlier release that took
// its Hub from the token at every start and refused only another, nonempty
// saved server. An empty server given by flag stays Solo. The
// token is not read; join tokens were retired in epic E6.
func LegacyJoinEnv(res *Resolver) bool {
	if res == nil {
		return false
	}
	set, err := res.Resolve(KeyServer)
	if err != nil || set.Source != SourceDefault && (set.Source != SourceFile || strings.TrimSpace(set.Value) != "") {
		return false
	}
	for _, name := range []string{EnvPrefix + "JOIN", EnvPrefix + "JOIN_FILE"} {
		if v, ok := res.lookupEnv(name); ok && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}
