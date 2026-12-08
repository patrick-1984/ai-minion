package cli

// minion_connect of the Minion app plugin (SCOPE REVISION 6): the person
// tells the Hub address in the conversation, once. It is kept as the setting
// server of the installation's config file (with hub_fingerprint when given),
// and the Worker of the installation starts again with it, so that it
// registers at that Hub like every Worker without an invitation: the Hub runs
// a sign-in, and minion_status shows its address and code.

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/mcp"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// claudeConnectWait bounds how long minion_connect waits for the Worker to
// show the sign-in before it answers with the status as it is.
var claudeConnectWait = 15 * time.Second

// settings returns the Hub address and the start time this process attaches
// with.
func (e *claudeEndpoint) settings() (hub string, started int64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.hub, e.started
}

// claudeHubFromOption reports whether the plugin's option (MINION_SERVER) set
// the Hub address; then it wins over the config file.
func claudeHubFromOption(res *config.Resolver) bool {
	r, err := res.Resolve(config.KeyServer)
	if err != nil || r.Source != config.SourceEnv {
		return false
	}
	v := strings.TrimSpace(r.Value)
	return v != "" && !strings.HasPrefix(v, "${")
}

// connect serves minion_connect: it checks the address and the fingerprint,
// keeps them in the config file of the installation, makes the Worker start
// again with them unless it is connected to that Hub already, and answers
// with the status once the Worker shows its registration (or after
// claudeConnectWait).
func (e *claudeEndpoint) connect(ctx context.Context, caller string, a mcp.ConnectArgs) (any, error) {
	hub, err := config.ValidateServerURL(a.HubURL)
	if err != nil {
		return nil, err
	}
	if hub == "" {
		return nil, errors.New("hub_url is required: the address of the Minion Hub, for example https://hub.example.com")
	}
	fp := strings.TrimSpace(a.HubFingerprint)
	if fp != "" {
		if _, err := identity.ParseFingerprintInput(fp); err != nil {
			return nil, errors.New("hub_fingerprint must be the Hub's fingerprint: 52 characters or six words, as Administration > " +
				"Hub identity shows it")
		}
	}
	cur, _ := e.settings()
	if e.fromOption {
		// Another spelling of the same address (a trailing slash, wss://)
		// is that address: the configured one stays in effect.
		if !sameHubAddress(cur, hub) {
			return nil, errors.New("the Minion app plugin's option hub_url is set (" + claudeHubLabel(cur) + ") and wins over minion_connect: " +
				"give that address in full (with any path after the host), or change it in the plugin's settings")
		}
		hub = cur
	}
	running, live := e.liveStatus(ctx)
	enrolled := running && live.Registration == nil && live.Reason != agent.ReasonNotEnrolled
	waiting := running && live.Registration != nil &&
		(live.Registration.State == proto.RegisterAwaitingLogin || live.Registration.State == proto.RegisterAwaitingApproval)
	// The stored state names the Hub the installation is bound to: the
	// identity it enrolled with, or the Hub of a registration record, which
	// a registration that stopped keeps too.
	sd, serr := claudeStoredState(ctx, e.stateDir)
	if !running {
		// No Worker answers: its stored state decides (an enrollment, or a
		// registration that waits, belongs to the Hub it was made with).
		if serr != nil {
			e.log.Warn("minion_connect cannot read the state of this Claude app installation", "error", serr.Error())
			return nil, errors.New("cannot read the state of this app's Minion Worker; ask again in a few seconds")
		}
		enrolled, waiting = sd.enrolled, sd.waiting
	} else if serr != nil {
		// The live state decides; the stored one only adds the binding.
		e.log.Debug("minion_connect cannot read the stored state of this Claude app installation", "error", serr.Error())
		sd = claudeStored{}
	}
	stored := e.storedHubSettings()
	if e.fromOption || stored.hub == "" {
		// The address in effect: the plugin's option wins over the file.
		stored.hub = cur
	}
	same := sameHubAddress(stored.hub, hub) && claudeSameHubIdentity(fp, stored.fp, sd)
	if sd.recordHub != "" && !sameHubAddress(sd.recordHub, hub) {
		same = false
		if !enrolled && !waiting {
			// A stopped registration keeps its record: the Worker resumes it
			// only at its Hub and would refuse any other one when it starts.
			return nil, errors.New("the Worker of this app keeps a registration bound to its Hub (" + claudeHubLabel(sd.recordHub) +
				"): call minion_connect with that address, or, to join another Hub, quit the Claude app and delete everything in " +
				"the folder " + claudeShownPath(e.stateDir) + " except " + config.WorkerConfigFile)
		}
	}
	// A registration record is bound to its Hub: when config.json names
	// another address (the Worker then cannot resume it), the record's own
	// address with a fingerprint that names its Hub (or none) repairs it.
	repair := !enrolled && sd.recordHub != "" && sameHubAddress(sd.recordHub, hub) && !sameHubAddress(stored.hub, hub) &&
		claudeSameHubIdentity(fp, "", sd)
	switch {
	case repair:
	case (enrolled || waiting) && same:
		return e.status(ctx, caller), nil
	case enrolled:
		return nil, errors.New("the Worker of this app has joined its Hub (" + claudeHubLabel(stored.hub) + "); its Hub settings do not change. " +
			"To join another Hub, remove it there first, quit the Claude app and delete the folder " + claudeShownPath(e.stateDir))
	case waiting:
		return nil, errors.New("the Worker of this app has a registration that waits at " + claudeHubLabel(stored.hub) + ": finish " +
			"the sign-in or the approval it waits for (minion_status shows how; an approver can also reject a request under " +
			"Registration requests), then call minion_connect again")
	}
	if err := e.saveHubSettings(hub, fp); err != nil {
		e.log.Warn("minion_connect cannot write the config file of this Claude app installation", "error", err.Error())
		return nil, errors.New("cannot keep the Hub address in " + claudeShownPath(filepath.Join(e.stateDir, config.WorkerConfigFile)) +
			"; see the Claude app's log of the Minion plugin")
	}
	e.mu.Lock()
	// The settings of this call are the newest: an attachment with them
	// makes a Worker that runs with older ones start again.
	e.setHubLocked(hub)
	e.superseded = false
	e.mu.Unlock()
	select {
	case e.hubSet <- struct{}{}:
	default:
	}
	if running {
		// The Worker reads its settings when it starts; the attachment
		// loop starts it again with these.
		// Only the Worker that was inspected stops: one started since then
		// (by another conversation) is not stopped on its state; the
		// attachment of these settings restarts it when it runs with others.
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, err := e.local.Call(cctx, agent.OpLocalStop, map[string]string{"instance": live.Instance})
		cancel()
		var pe *proto.Error
		switch {
		case errors.As(err, &pe) && pe.Code == proto.CodeConflict:
			e.log.Info("minion_connect: the Worker of this Claude app installation changed since it was inspected; it is not stopped")
		case err != nil:
			e.log.Warn("minion_connect: stop the Worker of this Claude app installation", "error", err.Error())
			return nil, errors.New("the Hub address was kept, but the Worker of this app did not stop: quit and reopen the Claude app")
		default:
			// Answer only from a Worker that runs with the new settings.
			e.waitGone(ctx, 15*time.Second)
		}
	}
	e.log.Info("minion_connect: the Hub address of this Claude app installation was set", "hub", claudeHubLabel(hub),
		"hub_fingerprint", fp != "")
	deadline := time.Now().Add(claudeConnectWait)
	for {
		st := e.status(ctx, caller)
		switch st.State {
		case claudeSignIn, claudeApproval, claudeConnected, claudeHubUnverified, claudeRegStopped, claudeRemoved:
			return st, nil
		}
		if time.Now().After(deadline) || !waitCtx(ctx, 250*time.Millisecond) {
			return st, nil
		}
	}
}

// liveStatus asks the Worker of the installation for its status; running is
// false when none answers.
func (e *claudeEndpoint) liveStatus(ctx context.Context) (running bool, r agent.LiveStatusReply) {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	raw, err := e.local.Call(cctx, agent.OpLocalStatus, nil)
	if err != nil {
		return false, r
	}
	if json.Unmarshal(raw, &r) != nil {
		return true, agent.LiveStatusReply{}
	}
	return true, r
}

// saveHubSettings keeps server (and hub_fingerprint when given) in the config
// file of the installation, private like the rest of its state folder.
func (e *claudeEndpoint) saveHubSettings(hub, fp string) error {
	if err := os.MkdirAll(e.stateDir, 0o700); err != nil {
		return err
	}
	if err := store.ProtectStateDir(e.stateDir); err != nil {
		return err
	}
	f, err := config.LoadFile(filepath.Join(e.stateDir, config.WorkerConfigFile))
	if err != nil {
		return err
	}
	if old, _, _ := f.Lookup(config.KeyServer); fp == "" && !sameHubAddress(old, hub) {
		// The fingerprint of another Hub never applies to this one.
		f.Delete(config.KeyHubFingerprint)
	}
	f.Set(config.KeyServer, hub)
	if fp != "" {
		f.Set(config.KeyHubFingerprint, fp)
	}
	return f.Save()
}

// reloadHub takes the Hub address that minion_connect of another process of
// this installation kept in the config file, unless the plugin's option set
// it here. A new address counts as newer settings.
func (e *claudeEndpoint) reloadHub() {
	if e.fromOption || e.stateDir == "" {
		return
	}
	f, err := config.LoadFile(filepath.Join(e.stateDir, config.WorkerConfigFile))
	if err != nil {
		return
	}
	v, ok, err := f.Lookup(config.KeyServer)
	if err != nil || !ok {
		return
	}
	hub, err := config.ValidateServerURL(v)
	if err != nil || hub == "" {
		return
	}
	e.mu.Lock()
	changed := hub != e.hub
	if changed {
		e.setHubLocked(hub)
	}
	e.mu.Unlock()
	if changed {
		select {
		case e.hubSet <- struct{}{}:
		default:
		}
	}
}

// setHubLocked takes hub as the Hub address of this process, with e.mu
// held. The attachment to a Worker of the old address ends and its session
// no longer counts: the next attachment carries this address (the Worker
// starts again with it), and until then this conversation is not ready and
// shows no sign-in of the old Hub.
func (e *claudeEndpoint) setHubLocked(hub string) {
	e.hub, e.hubErr, e.started = hub, nil, time.Now().UnixNano()
	e.session = ""
	if e.cancelAttach != nil {
		e.cancelAttach()
	}
}

// storedHub is the Hub address and fingerprint kept in the config file.
type storedHub struct{ hub, fp string }

// storedHubSettings reads server and hub_fingerprint of the config file of
// the installation; empty when it has none.
func (e *claudeEndpoint) storedHubSettings() storedHub {
	f, err := config.LoadFile(filepath.Join(e.stateDir, config.WorkerConfigFile))
	if err != nil {
		return storedHub{}
	}
	h, _, _ := f.Lookup(config.KeyServer)
	fp, _, _ := f.Lookup(config.KeyHubFingerprint)
	return storedHub{hub: strings.TrimSpace(h), fp: strings.TrimSpace(fp)}
}

// sameHubAddress reports whether a and b reach the same Hub endpoint, as
// the Worker's connection sees it (transport.ConnectURL).
func sameHubAddress(a, b string) bool {
	ca, err1 := transport.ConnectURL(a)
	cb, err2 := transport.ConnectURL(b)
	return err1 == nil && err2 == nil && ca == cb
}

// claudeStored is the stored state of an installation: whether it is
// enrolled or has a registration that waits, the enrollment (nil when not
// enrolled), the authenticated root of the Hub of a registration record (nil
// without one) and the Hub address of that record ("" without one).
type claudeStored struct {
	enrolled, waiting bool
	enr               *agent.Enrollment
	root              ed25519.PublicKey
	recordHub         string
}

// claudeStoredState reads the stored state of the installation, read only.
// A state folder without a database has none.
func claudeStoredState(ctx context.Context, stateDir string) (claudeStored, error) {
	var out claudeStored
	if _, err := os.Stat(filepath.Join(stateDir, store.DBFile)); errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	// Read only: no migration and no other change before minion_connect
	// decides (the Worker migrates when it starts).
	st, err := store.OpenReadOnlyContext(ctx, stateDir)
	if err != nil {
		return out, err
	}
	defer func() { _ = st.Close() }()
	enr := agent.NewEnrollments(st, stateDir)
	got, enrolled, err := enr.Load(ctx)
	if err != nil {
		return claudeStored{}, err
	}
	rec, waiting, err := enr.LoadRegisterResume(ctx)
	if err != nil {
		return claudeStored{}, err
	}
	out.enrolled, out.waiting = enrolled, waiting
	if enrolled {
		out.enr = &got
	}
	if waiting {
		out.root, out.recordHub = rec.RootPub, rec.HubURL
	}
	return out, nil
}

// claudeSameHubIdentity reports whether the fingerprint supplied to
// minion_connect names the Hub the installation is bound to: the stored
// fingerprint text, compared as fingerprints (letter case and separators do
// not matter); for an enrolled Worker also its Hub as the Worker's own start
// checks it (the pinned key, or a verified earlier key of a Hub that rotated
// it, agent.ExpectationNamesEnrolled); for a registration record its
// authenticated root. A Hub with a publicly trusted certificate keeps no
// fingerprint text. No supplied fingerprint asks for nothing.
func claudeSameHubIdentity(supplied, stored string, sd claudeStored) bool {
	if supplied == "" {
		return true
	}
	m, err := identity.ParseFingerprintInput(supplied)
	if err != nil {
		return false
	}
	if stored != "" {
		if sm, err := identity.ParseFingerprintInput(stored); err == nil {
			// One of them may be in full, the other as six words.
			if m == sm || (sm.Full() && m.MatchesFingerprint(sm.Fingerprint())) || (m.Full() && sm.MatchesFingerprint(m.Fingerprint())) {
				return true
			}
		}
	}
	if sd.enr != nil && agent.ExpectationNamesEnrolled(*sd.enr, m) {
		return true
	}
	return len(sd.root) == ed25519.PublicKeySize && m.Matches(sd.root)
}
