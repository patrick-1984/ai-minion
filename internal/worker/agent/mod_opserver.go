package agent

import (
	"context"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/transport"
	"github.com/patrick-1984/ai-minion/internal/worker/term"
)

// Module name and start order of the Hub op server and event stream. It
// starts after the connector (order 200), whose links it serves.
const (
	// ModuleOpServer is the name of the op server and event stream module.
	ModuleOpServer = "opserver"
	// OrderOpServer is its start order.
	OrderOpServer = 210
)

func init() { RegisterModule(ModuleOpServer, OrderOpServer, startOpServer) }

// opServerDeps are the seams of the module that tests replace.
type opServerDeps struct {
	clock transport.Clock
}

func startOpServer(ctx context.Context, env *Env) (StopFunc, error) {
	return opServerDeps{}.start(ctx, env)
}

// start registers the op server and the event publisher as handlers of every
// Hub link. The event publisher ends with the link. The op server returns a
// stop hook that ends admission and waits for the writes in flight: a write is
// never cut off (AD-15), so it must finish before the modules that start
// earlier (the connector, the core with the store and the host) are stopped.
func (d opServerDeps) start(_ context.Context, env *Env) (StopFunc, error) {
	s := env.Settings()
	log := s.logger()
	c, err := Require[*Connector](env)
	if err != nil {
		return nil, err
	}
	ex, err := Require[*Executor](env)
	if err != nil {
		return nil, err
	}
	policy, err := Require[*Policy](env)
	if err != nil {
		return nil, err
	}
	host, err := Require[term.SessionHost](env)
	if err != nil {
		return nil, err
	}
	interval, err := ResolvePollInterval(s.Resolver)
	if err != nil {
		return nil, err
	}

	var moved func(uint64) bool
	if enr, ok := lookupService[*Enrollments](env.rt); ok && enr != nil {
		moved = enr.Moved
	}
	// The connector module provides the receiver before it dials (so that the
	// first hello announces the feature); a core without it gets its own.
	rcv, haveRcv := lookupService[*ReadbackReceiver](env.rt)
	if !haveRcv || rcv == nil {
		rcv = NewReadbackReceiver(log, moved)
		haveRcv = false
	}
	var workPaused func() bool
	if ps, ok := lookupService[*PauseService](env.rt); ok && ps != nil && ps.Work() != nil {
		workPaused = ps.Work().Paused
	}
	var hubPol HubPolicySink
	if hp, ok := lookupService[*HubPolicyReceiver](env.rt); ok && hp != nil {
		hubPol = hp
	}
	srv, err := NewOpServer(OpServerConfig{Executor: ex, Policy: policy, Readback: rcv, HubPolicy: hubPol, Revoker: c, Maps: c, WorkPaused: workPaused, Logger: log})
	if err != nil {
		return nil, err
	}
	reader, _ := ex.state.(nativeStateReader)
	obs, err := NewHostObserver(HostObserverConfig{Host: host, Classifier: ex.classify, Policy: policy, Logger: log, nativeState: reader, Kept: ex.keptForState()})
	if err != nil {
		return nil, err
	}
	cfg := EventConfig{Observer: obs, Interval: interval, Clock: d.clock, Logger: log, TrackPublished: env.Settings().Managed.Claude}
	if health, err := Require[*SessionListHealth](env); err == nil {
		cfg.OnObserve = health.Set
	}
	pub, err := NewEventPublisher(cfg)
	if err != nil {
		return nil, fmt.Errorf("event stream: %w", err)
	}
	if err := Provide(env, srv); err != nil {
		return nil, err
	}
	if !haveRcv {
		if err := Provide(env, rcv); err != nil {
			return nil, err
		}
	}
	if err := Provide(env, pub); err != nil {
		return nil, err
	}
	c.OnLink("op-server", srv.Serve)
	c.OnLink("events", pub.Serve)
	log.Info("hub op server and event stream registered", "poll_interval", interval.String())
	return srv.Stop, nil
}
