package api

// Tests of the event registration_request on the event feed (epic E2, H28;
// P7, P21): it goes to admin principals only.

import (
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// evAllScope is the scope of a key that reaches every resource with read
// and manage.
type evAllScope struct{}

func (evAllScope) Actions(authz.ResolvedResource) []ops.Action {
	return []ops.Action{ops.ActionRead, ops.ActionManage}
}

// registration_request reaches an admin's stream, with or without
// ?all=true, and an admin's key whose scope reaches every user. It does not
// reach a user, a narrower key of the admin, a key bound to a Worker, a key
// of a user, or a stream narrowed to one Worker. It names no Worker.
func TestRegistrationsMenuEventGoesToAdminPrincipals(t *testing.T) {
	r := newEvRig(t, nil)
	r.feed(wRoot, ss("r", "shell", "stable", ""))
	r.auth.grant("rootkey", authz.NewAPIKeyPrincipal(evRoot, evAllScope{}, ""))
	r.auth.grant("narrowkey", authz.NewAPIKeyPrincipal(evRoot, evScope{workers: map[string]bool{wRoot: true}}, ""))
	r.auth.grant("boundkey", authz.NewAPIKeyPrincipal(evRoot, evAllScope{}, wRoot))
	r.auth.grant("alicekey", authz.NewAPIKeyPrincipal(evAlice, evAllScope{}, ""))

	type stream struct {
		name string
		c    *sseClient
	}
	open := func(cred, query string) stream {
		c := r.open(cred, query)
		if c.resp.StatusCode != 200 {
			t.Fatalf("%s%s: %d", cred, query, c.resp.StatusCode)
		}
		c.expect("snapshot")
		return stream{cred + query, c}
	}
	get := []stream{open("root", ""), open("root", "?all=true"), open("rootkey", "")}
	not := []stream{open("alice", ""), open("bob", "?all=true"), open("narrowkey", "?all=true"), open("alicekey", ""),
		open("root", "?all=true&worker=nuc")}
	if c := r.open("boundkey", ""); c.resp.StatusCode == 200 {
		c.expect("snapshot")
		not = append(not, stream{"boundkey", c})
	}

	r.hub.PublishRegistrationRequest()
	for _, s := range get {
		ev := decodeEvent(t, s.c.expect(workers.EventRegistrationRequest))
		if ev.Type != workers.EventRegistrationRequest || ev.WorkerID != "" || ev.Worker != "" || ev.Session != "" {
			t.Errorf("%s: event = %+v", s.name, ev)
		}
	}
	for _, s := range not {
		s.c.none()
	}

	// A user who loses the admin role no longer gets it.
	r.world.set(func() { r.world.users[evRoot] = authz.UserState{Role: authz.RoleUser, Active: true} })
	r.hub.PublishRegistrationRequest()
	for _, s := range get {
		s.c.none()
	}
}
