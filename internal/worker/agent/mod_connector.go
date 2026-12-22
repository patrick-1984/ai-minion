package agent

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"github.com/patrick-1984/ai-minion/internal/version"
	"path/filepath"
	"runtime"
	"sort"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/diag"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// Module name and start order of the Hub connector. It starts after the core
// module (order 100) whose store, policy and executor it needs, and leaves
// room before it for the modules that register link handlers.
const (
	// ModuleConnector is the name of the Hub connector module.
	ModuleConnector = "connector"
	// OrderConnector is its start order.
	OrderConnector = 200
)

func init() { RegisterModule(ModuleConnector, OrderConnector, startConnector) }

// Ops returns the names of the ops this executor implements, sorted. The
// Worker announces them in its hello (AD-4), so the Hub never dispatches an op
// that it does not serve.
func (e *Executor) Ops() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]string, 0, len(e.handlers))
	files := e.filesAnnounced()
	for name := range e.handlers {
		if ops.IsFileOp(name) && !files {
			// The file ops are announced only with files.v1 (NFR-8).
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Features returns the proto.Feature* names this Worker really implements,
// sorted. The Worker announces them in its signed hello (spine AM-13), so that
// the Hub does not hand a request that relies on a safeguard to a Worker
// without it. The answer binding, the atomic submit and the message id of a
// pipe delivery are code of this executor; the verbatim text and the listing
// of session instance ids are properties of the terminal host and are
// announced only when the host guarantees them. proto.FeatureSessionInstanceV1
// is never announced: the Worker does not refuse a target of another instance
// yet.
//
// The safeguards of an op are announced only with the op: an executor that
// does not serve answer, pipe_send or send_text ([Executor.Restrict]) does not
// announce them.
func (e *Executor) Features() []string {
	var out []string
	if e.handles(ops.OpAnswer) {
		out = append(out, proto.FeatureAnswerReviewed)
	}
	if e.handles(ops.OpPipeSend) {
		out = append(out, proto.FeaturePipeCausal)
	}
	if e.handles(ops.OpSendText) {
		out = append(out, proto.FeatureSendTextSubmit, proto.FeatureSendTextAgentOnly, proto.FeatureSendTextShell)
	}
	if term.IsVerbatim(e.host) {
		out = append(out, proto.FeatureTextVerbatim)
	}
	if term.ReportsInstances(e.host) {
		out = append(out, proto.FeatureSessionInstanceIDListV1)
	}
	if host, ok := e.monitorHost(); ok && e.handles(ops.OpWorkerUsage) && e.handles(ops.OpSendText) {
		out = append(out, proto.FeatureUsageMonitorV1)
		if runtime.GOOS == "linux" && host.UsageMonitorInputSupported() {
			out = append(out, proto.FeatureUsagePrivateMonitorV1, proto.FeatureUsageMonitorModelV1)
		}
	}
	if _, ok := e.host.(usageProfileHost); ok && runtime.GOOS == "linux" && e.handles(ops.OpWorkerUsage) {
		out = append(out, proto.FeatureClaudeQuotaV1)
	}
	if e.handles(ops.OpUsageMaintenance) {
		out = append(out, proto.FeatureUsageMaintenanceV1)
	}
	if e.handles(ops.OpUsageContextClear) {
		out = append(out, proto.FeatureUsageContextClearV1)
	}
	if e.handles(ops.OpHarnessUpdates) {
		out = append(out, proto.FeatureHarnessUpdatesV1)
	}
	if e.keepService() != nil {
		out = append(out, proto.FeatureSessionKeepV1)
	}
	if e.filesAnnounced() {
		out = append(out, proto.FeatureFilesV1)
		if f := e.Files(); f != nil && f.WorkerScope() {
			out = append(out, proto.FeatureFilesWorkerScopeV1, proto.FeatureFilesWorkerGrantV1)
		}
	}
	if e.appInstall.Load() != nil {
		out = append(out, proto.FeatureAppInstallV1, proto.FeatureAppInstallJobsV1, proto.FeatureAndroidControllerV1,
			proto.FeatureManagedUpdateIdleV1)
	}
	return proto.NormaliseFeatures(out)
}

// hubPolicyFile is true for the build that keeps the device's Hub policy for
// an app (the Android app, D10); tests set it.
var hubPolicyFile = runtime.GOOS == "android"

// connectorDeps are the seams of the connector module that tests replace.
type connectorDeps struct {
	dialer Dialer
	clock  transport.Clock
}

// startConnector is the module start function. It provides *Enrollments and
// *Connector to later modules and runs the connector until the Worker stops.
// A Worker without a Hub URL stays idle (Solo): the module still starts, so
// that a later `minion worker config set server` or enrollment needs no
// different code path.
func startConnector(ctx context.Context, env *Env) (StopFunc, error) {
	return connectorDeps{dialer: NewHubDialer()}.start(ctx, env)
}

func (d connectorDeps) start(ctx context.Context, env *Env) (StopFunc, error) {
	s := env.Settings()
	log := s.logger()
	st, err := Require[*store.Store](env)
	if err != nil {
		return nil, err
	}
	policy, err := Require[*Policy](env)
	if err != nil {
		return nil, err
	}
	ex, err := Require[*Executor](env)
	if err != nil {
		return nil, err
	}

	var hub config.WorkerHub
	if s.Resolver != nil {
		if hub, err = config.ResolveWorkerHub(s.Resolver); err != nil {
			return nil, err
		}
	}
	enr := NewEnrollments(st, s.StateDir)
	if rec, ok, err := enr.RecoverHub(ctx, s.Resolver); err != nil {
		return nil, fmt.Errorf("read the enrollment: %w", err)
	} else if ok {
		hub.Server = rec.URL
		if hub.Fingerprint == "" {
			hub.Fingerprint = rec.Fingerprint
		}
		log.Info("recovered the Hub address from the enrollment (a join that did not finish saving its settings, or a join token of an earlier release)", "hub", hubLabel(rec.URL))
	}
	if hub.Server == "" {
		if u, ok := recoverRegistrationHub(ctx, s, enr); ok {
			hub.Server = u
		}
	}
	// A configured hub_fingerprint that is malformed refuses the start: it is
	// never read as "absent" (the operator asked for a check).
	expect, err := ParseHubExpectation(hub.Fingerprint)
	if err != nil {
		return nil, err
	}
	host, _ := Require[term.SessionHost](env)
	hostInfo, hostErr := Require[*SessionHostInfo](env)
	hostKind := ""
	if hostErr == nil {
		hostKind = hostInfo.Kind
	}
	su, facts, features := setupSelfUpdate(log, s, ex, host, hostKind)
	master := masterFeature(env)
	if master != nil {
		baseFeatures := features
		features = func() []string {
			return proto.NormaliseFeatures(append(baseFeatures(), proto.FeatureMasterSessionV1))
		}
	}
	// policy.map (epic E4): the op server module, which every Worker runs
	// after this one, hands the Hub's signed access maps to this connector
	// (OpServerConfig.Maps), which applies them; in map enforcement the op
	// server decides every request of the Hub by the map.
	{
		baseFeatures := features
		features = func() []string {
			return proto.NormaliseFeatures(append(baseFeatures(), proto.FeaturePolicyMap))
		}
	}
	// call.sign (epic E5): on a connection whose welcome states call_sign_v1
	// the call clients of this Worker (the hub pipe module, the master lane)
	// sign every call that can reach a Worker, and the op server verifies the
	// proof of a calling Worker on the Hub's requests (call_verify.go).
	{
		baseFeatures := features
		features = func() []string {
			return proto.NormaliseFeatures(append(baseFeatures(), proto.FeatureCallSign))
		}
	}
	// The native Worker uses its two composed modules to forward desktop
	// operations. The signed hello lets an owner choose an eligible Worker.
	if supportsRDPForward(s.Managed) && env.rt.reg.has(ModuleLocalAPI) && env.rt.reg.has(ModuleHubPipe) {
		baseFeatures := features
		features = func() []string {
			return proto.NormaliseFeatures(append([]string{proto.FeatureRDPForward}, baseFeatures()...))
		}
	}
	// The read-back receiver exists before the connector dials, so that the
	// very first signed hello already carries usage_readback_v1: a Hub decides
	// once per connection whether to deliver, and a hello without the feature
	// would withhold every nomination and withdrawal from a healthy first link.
	// The announcement stands while the Worker can publish; the presence module
	// attaches the publisher later and withdraws the feature (SetUnavailable)
	// only if it cannot publish, and a frame in that gap is answered "busy".
	rcv := NewReadbackReceiver(log, enr.Moved)
	rcv.SetGuard(enr.WithEnrollmentIfLive)
	rcv.SetTombstoneDir(s.StateDir)
	if s.Managed.Claude {
		// The Worker of a Claude app has no presence record to publish to.
		rcv.SetUnavailable()
	}
	// D10: the Android app build keeps the Hub policy of its device and
	// takes it live (hub.policy control frame).
	var hubPol *HubPolicyReceiver
	if hubPolicyFile && s.StateDir != "" {
		hubPol = NewHubPolicyReceiver(s.StateDir, policy.WorkerID)
		if err := Provide(env, hubPol); err != nil {
			return nil, err
		}
	}
	{
		baseFeatures := features
		features = func() []string {
			out := baseFeatures()
			if hubPol != nil {
				out = append(append([]string(nil), out...), proto.FeatureHubPolicyV1)
			}
			if rcv.Ready() {
				out = append(append([]string(nil), out...), proto.FeatureUsageReadbackV1)
			}
			return proto.NormaliseFeatures(out)
		}
	}
	health, _ := Require[*SessionListHealth](env)
	// The session host, whether its sessions are hidden (the Hub's
	// hidden_sessions policy reads it) and the latest listing error (v0.10.0).
	// A missing service (a test core) leaves them unknown.
	base := facts
	facts = func() transport.WorkerFacts {
		f := base()
		hostInfo.applyTo(&f)
		applyListHealth(&f, health)
		f.LoginStartupOutdated = s.LoginStartupOutdated
		// The Worker's own restrictions, so the Hub names the side of a
		// refusal (AND-25).
		f.LocalPreviewOnly, f.NewSessionsOff = policy.LocalPreviewOnly(), !policy.NewSessionsAllowed()
		if fs := ex.Files(); fs != nil && fs.Announce() {
			f.FileTransfer = fs.Mode()
		}
		return f
	}
	dbg := setupDebugRemote(log, s, ex)
	// The diagnostics journal and the device status of the Android app
	// (AND-08, AND-10, C2): read-only diagnostics for the owner and the
	// administrators, independent of remote debug.
	var journal *diag.Journal
	var devStatus *diag.Watcher
	if s.Managed.Android && s.StateDir != "" {
		if j, err := diag.Open(s.StateDir); err != nil {
			log.Warn("no diagnostics journal", "error", err.Error())
		} else {
			journal = j
			dbg.journal = j
		}
		devStatus = diag.NewWatcher(s.StateDir, 0)
	}
	ldiag := newLinkDiag(journal, devStatus, log)
	ldiag.fileMode = func() string {
		if fs := ex.Files(); fs != nil && fs.Announce() {
			return fs.Mode()
		}
		return ""
	}
	if su != nil {
		su.planned = ldiag.Planned
	}
	{
		baseFeatures := features
		features = func() []string {
			out := append(append([]string(nil), baseFeatures()...), proto.FeatureDiagReportV1, proto.FeatureUsageRestrictedV1)
			if journal != nil {
				out = append(out, proto.FeatureDiagReadV1)
			}
			if devStatus != nil {
				out = append(out, proto.FeatureAndroidStatusV1)
			}
			return proto.NormaliseFeatures(out)
		}
	}
	facts = withDebugFact(facts, dbg)
	if devStatus != nil {
		baseFacts := facts
		facts = func() transport.WorkerFacts {
			f := baseFacts()
			if st := devStatus.Current(); st != nil {
				f.AndroidStatus = &st
			}
			return f
		}
	}
	// The saved pause applies from the first cycle.
	pause := NewPauseService(s.StateDir, log)
	// The Hub reads the work pause and resumes work (AND-09); registered
	// before the connector so that the first hello announces both ops.
	if pw := pause.Work(); pw != nil {
		wr := &workPauseRemote{wp: pw}
		if p := ex.Policy(); p != nil {
			wr.workerID = p.WorkerID
		}
		wr.onChange = func(st ops.WorkPauseState) {
			log.Info("work resumed through the Hub", "revision", st.Revision)
		}
		wr.register(ex)
	}
	c, err := NewConnector(ConnectorConfig{
		Pause:              pause.Gate(),
		HubURL:             hub.Server,
		Name:               s.Name,
		Ops:                ex.Ops,
		Features:           features,
		Facts:              facts,
		Key:                enr.LoadKey,
		Out:                s.Out,
		Enrollment:         enr,
		ConsumeUsageIntent: st.ConsumeUsageIntent,
		UsageEnabled:       st.UsageEnabled, UsageConsent: st.UsageConsent,
		PolicyLog: st,
		OnWelcomeStored: func(w HubWelcome, hubPub ed25519.PublicKey) {
			rcv.WelcomeStored(w.WorkerID, w.OwnerID, hubPub, w.Pending)
			// The app of this build reads the Unattended preset (C1).
			if hubPol != nil && !w.Pending {
				if _, err := WriteHubPolicyFile(s.StateDir, HubPolicyValues{Unattended: w.Policy.Unattended, MigrateAsk: w.Policy.MigrateAsk,
					FilesSend: w.Policy.FilesSend, FilesReceive: w.Policy.FilesReceive}, time.Now()); err != nil {
					log.Warn("cannot keep the Hub policy for the app", "error", err.Error())
				}
			}
		},
		OnHubPinChanged: func() {
			rcv.Clear()
			// Another Hub: what the previous one said about this device is void.
			if hubPol != nil {
				ForgetHubPolicy(s.StateDir)
			}
		},
		OnRevoked:       claudeRevoked(s, log, env.RequestStop),
		Diag:            ldiag,
		UsageRestrict:   ex.SetUsageRestricted,
		OnNetworkChange: transport.HubDialNetworkChanged,
		Policy:          policy,
		Dialer:          d.dialer,
		Clock:           d.clock,
		Session: transport.SessionOptions{Keepalive: transport.KeepaliveConfig{
			Clock: d.clock, Interval: transport.WorkerKeepaliveInterval, DeadAfter: transport.WorkerDeadAfter,
		}, FrameTap: env.Settings().TrafficTap},
		Logger: log,
	})
	if err != nil {
		return nil, err
	}
	if master != nil {
		c.OnLink("master", master.serve)
	}
	if journal != nil {
		c.SeedLastVerified(journal.LastConnected())
	}
	if err := Provide(env, enr); err != nil {
		return nil, err
	}
	if err := Provide(env, rcv); err != nil {
		return nil, err
	}
	// The registration that waits shows itself through the local status, and
	// its provider choice comes back through the control socket.
	registration := NewRegistrationStatus()
	if err := Provide(env, registration); err != nil {
		return nil, err
	}
	if err := Provide(env, c); err != nil {
		return nil, err
	}
	pause.settled = func() bool {
		st := c.Status()
		return st.State == ConnIdle && st.Reason == ReasonPaused
	}
	if err := Provide(env, pause); err != nil {
		return nil, err
	}
	su.hubRange = func() *version.ProtoRange { return connectorHubRange(c) }
	if err := c.applyStoredPolicy(ctx); err != nil {
		return nil, fmt.Errorf("apply the stored Hub policy: %w", err)
	}
	// The setting on a paired Worker is compared with the pin before the
	// connector starts (the three cases of CheckEnrolledHub).
	if err := CheckEnrolledHub(ctx, enr, expect, s.Out, log); err != nil {
		return nil, fmt.Errorf("check the paired Hub against hub_fingerprint: %w", err)
	}
	if hub.Server == "" {
		log.Info("no hub configured; the Worker runs alone (Solo). Set --server to connect to a Hub")
	} else {
		log.Info("hub connector started", "hub", hubLabel(hub.Server))
	}
	if hub.Insecure || hub.CAFile != "" {
		log.Debug("hub_insecure and hub_ca_file apply to plain HTTPS calls only; the Worker's hub connection is authenticated by its pin")
	}

	// What an interrupted reset staged is settled against the enrollment
	// before the connector can change it (P6). The wait for the enrollment
	// lock is bounded: a pairing in another process holds it across round
	// trips, and the next start settles again.
	sctx, scancel := context.WithTimeout(ctx, stateLockWait)
	err = ReconcileStagedRevocations(sctx, enr.repo, s.StateDir)
	scancel()
	if err != nil {
		log.Warn("cannot settle the revocations an interrupted reset left; they stay staged", "error", err.Error())
	}
	// The loop ends through its own context, not the start context: that one
	// ends when the shutdown begins, before the modules are stopped in order.
	loopCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Run(loopCtx)
	}()
	if devStatus != nil {
		go devStatus.Run(loopCtx)
	}
	// Old identities that `minion worker up --new-key` replaced are revoked
	// at their Hub from here, with the same dialer (Story 4.7).
	ret, err := NewRetirer(RetirerConfig{
		Store: enr.RetiredStore(), Dialer: d.dialer, Name: s.Name, Clock: d.clock, Pause: pause.Gate(),
		Session: transport.SessionOptions{Keepalive: transport.KeepaliveConfig{Clock: d.clock}},
		Logger:  log,
	})
	if err != nil {
		cancel()
		<-done
		return nil, err
	}
	retDone := make(chan struct{})
	go func() {
		defer close(retDone)
		ret.Run(loopCtx)
	}()
	commitDone := make(chan struct{})
	go func() {
		defer close(commitDone)
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		// Only a Worker that started every module may commit an update.
		commitAfter(loopCtx, s.StateDir, version.Version, func() updateHealth {
			if !env.Started() {
				return healthNone
			}
			return connectorHealth(c.Status(), s.StateDir)
		}, tick.C)
	}()
	regDone := make(chan struct{})
	go func() {
		defer close(regDone)
		// A registration talks to the Hub: it waits for the resume, and a
		// pause during it ends the attempt, which starts over after the
		// resume.
		for loopCtx.Err() == nil {
			if waitUnpaused(loopCtx, pause.Gate()) != nil {
				return
			}
			pctx, end, ok := pause.Gate().beginWork(loopCtx)
			if !ok {
				continue
			}
			d.autoRegister(pctx, s, hub.Server, expect, enr, facts, registration)
			if !end() {
				return
			}
		}
	}()
	return func(stopCtx context.Context) error {
		cancel()
		for _, ch := range []chan struct{}{done, retDone, regDone, commitDone} {
			select {
			case <-ch:
			case <-stopCtx.Done():
				return errors.New("the hub connector did not stop in time")
			}
		}
		return nil
	}, nil
}

// pendingRegistrationHub returns the Hub address of a Worker that is not
// enrolled and holds the record of a registration that waits: the
// registration resume record, or the enrolment resume record of a code
// exchange whose answer was lost. Both are written only after the exchange
// authenticated that Hub, and only until the Worker is enrolled or reset.
func pendingRegistrationHub(ctx context.Context, enr *Enrollments) (string, bool) {
	if _, enrolled, err := enr.Load(ctx); err != nil || enrolled {
		return "", false
	}
	u := ""
	if rec, ok, err := enr.LoadRegisterResume(ctx); err == nil && ok {
		u = rec.HubURL
	} else if er, ok, err := enr.LoadEnrollResume(ctx); err == nil && ok {
		u = er.HubURL
	}
	if u == "" || validateHubURL(u) != nil {
		return "", false
	}
	return u, true
}

// recoverRegistrationHub returns the Hub address of a first install that
// stopped after the Hub had the Worker key and before the settings were saved
// (flow 4.3): the address of the Hub that the record of the registration
// that waits authenticated ([pendingRegistrationHub]), for the registration
// and the connection after the approval. It saves that address as the
// setting server, as the interrupted setup would have, so that the Worker
// still connects after its next restart, when the record is gone. A server
// that is set at all, also an empty one that keeps the Worker in Solo mode,
// is left as it is and nothing is recovered.
func recoverRegistrationHub(ctx context.Context, s Settings, enr *Enrollments) (string, bool) {
	if s.Resolver != nil {
		if set, err := s.Resolver.Resolve(config.KeyServer); err != nil || set.Source != config.SourceDefault {
			return "", false
		}
	}
	u, ok := pendingRegistrationHub(ctx, enr)
	if !ok {
		return "", false
	}
	log := s.logger()
	log.Info("recovered the Hub address from the registration that waits (an install that did not finish saving its settings)",
		"hub", hubLabel(u))
	if err := saveRecoveredServer(s, u); err != nil {
		log.Warn("cannot save the recovered Hub address in the config file; the Worker uses it until it stops. Run minion worker up "+
			"--server with that address to keep it", "hub", hubLabel(u), "error", err.Error())
	}
	return u, true
}

// saveRecoveredServer writes hubURL as the setting server into the config
// file of s, under the config lock of the `worker config` commands and into a
// fresh copy of the file, unless the file names a server meanwhile.
func saveRecoveredServer(s Settings, hubURL string) error {
	var f interface{ Path() string }
	if s.Resolver != nil {
		f, _ = s.Resolver.File.(interface{ Path() string })
	}
	if f == nil || f.Path() == "" {
		return errors.New("the Worker has no config file")
	}
	release, err := lockConfig(filepath.Join(filepath.Dir(f.Path()), configLockName))
	if err != nil {
		return err
	}
	defer release()
	fresh, err := config.LoadFile(f.Path())
	if err != nil {
		return err
	}
	if _, has, err := fresh.Lookup(config.KeyServer); has || err != nil {
		return err
	}
	fresh.Set(config.KeyServer, hubURL)
	if err := fresh.Save(); err != nil {
		return err
	}
	if mem, ok := f.(interface{ Set(key, value string) }); ok {
		mem.Set(config.KeyServer, hubURL)
	}
	return nil
}

// autoRegister continues the registration of a Worker that has a Hub address,
// no enrollment and the record of a registration that waits (epic E2): the
// service keeps waiting for the approval, also after a restart, and shows the
// registration in the local status. That record may also be the enrolment
// resume record of a code exchange whose answer was lost (flow 4.3), when
// the Hub holds a request of this Worker key. It reports whether there was
// such a record.
func (d connectorDeps) autoRegister(ctx context.Context, s Settings, hubURL string, expect identity.FingerprintMatcher, enr *Enrollments,
	facts func() transport.WorkerFacts, status *RegistrationStatus) bool {
	if hubURL == "" || enr == nil {
		return false
	}
	if _, enrolled, err := enr.Load(ctx); err != nil || enrolled {
		return false
	}
	// The Worker of a Claude app registers like a Worker that runs
	// "minion worker up" without a code: it has no screen for a pairing code
	// but the conversation, where only the sign-in is shown.
	_, ok, err := enr.LoadRegisterResume(ctx)
	if err != nil {
		if s.Managed.Claude {
			status.set(&RegistrationView{State: RegistrationStopped, Error: "read the registration record: " + err.Error()})
			<-ctx.Done()
			return true
		}
		return false
	}
	fromCode := false
	if !ok {
		// A code exchange whose answer was lost (flow 4.3): the request of a
		// pre-registration may wait at the Hub for this Worker key.
		er, ok, err := enr.LoadEnrollResume(ctx)
		switch {
		case err == nil && ok && sameHubAddress(er.HubURL, hubURL):
			fromCode = true
		case !s.Managed.Claude:
			return false
		}
	}
	log := s.logger()
	r, err := NewRegisterer(RegisterConfig{
		Enrollment: enr, HubURL: hubURL, Name: s.Name, Facts: facts, ExpectHub: expect, Status: status, Clock: d.clock, Logger: log,
		PageChoice: s.Managed.Claude, ResumeCodeExchange: fromCode,
	})
	if err != nil {
		log.Warn("cannot continue the registration", "error", err.Error())
		return true
	}
	log.Info("this Worker waits for its registration at the Hub; the service keeps waiting (minion worker status shows it)",
		"hub", hubLabel(hubURL))
	if _, err := r.Run(ctx); err != nil && ctx.Err() == nil {
		if errors.Is(err, errNoCodeRequest) {
			log.Info("no registration request waits for this Worker at the Hub", "hub", hubLabel(hubURL))
			return false
		}
		log.Warn("registration stopped", "error", err.Error())
		if s.Managed.Claude {
			// The status shows why (also for a stop before the first
			// view, such as a record of another Hub); the app's Worker
			// starts over only when it starts again (minion_connect, the
			// next start of the app).
			if v, ok := status.Current(); !ok || (v.State != RegistrationStopped && v.State != RegistrationRejected && v.State != RegistrationExpired) {
				status.set(&RegistrationView{State: RegistrationStopped, Error: err.Error()})
			}
			<-ctx.Done()
		}
	}
	return true
}

// connectorHealth is the crash guard's view of the connector: connected, or
// idle on purpose because the operator quarantined the Hub, or because the
// Worker is not enrolled (the enrollment was removed here with --forget or by
// the Hub, or it waits to be enrolled). Not enrolled is a deliberate state of a
// working binary that read its enrollment: the update is committed, since a
// rollback would restore the pre-migration database and lose a pairing made
// meanwhile. An unreachable Hub (backoff) stays healthNone.
func connectorHealth(st Status, _ string) updateHealth {
	switch {
	case st.State == ConnConnected:
		return healthConnected
	case st.State == ConnIdle && (st.Reason == ReasonQuarantined || st.Reason == ReasonNotEnrolled):
		return healthTrustHold
	}
	return healthNone
}
