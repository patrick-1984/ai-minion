package policymap

import (
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// View returns m in readable form, in the order of its one encoding, without
// the keys of the Workers: what the views of "who can access this Worker"
// show (proposal P9), `minion worker status` on the Worker and the Worker page
// of the Hub. No decision reads it.
func (m Map) View() ops.WorkerAccessMap {
	c := m.canonical()
	v := ops.WorkerAccessMap{
		Serial: c.Serial, WorkerID: c.WorkerID, IssuedAt: ops.Timestamp(time.UnixMilli(c.IssuedAt).UTC()),
		Self:  ops.WorkerAccessSelf{PreviewOnly: c.Self.PreviewOnly, WorkerActions: c.Self.WorkerActions},
		Peers: make([]ops.WorkerAccessPeer, 0, len(c.Peers)), Users: make([]ops.WorkerAccessUser, 0, len(c.Users)),
	}
	for _, p := range c.Peers {
		vp := ops.WorkerAccessPeer{WorkerID: p.WorkerID, Name: p.Name, OwnerID: p.OwnerID, Rules: make([]ops.WorkerAccessRule, 0, len(p.Rules))}
		for _, r := range p.Rules {
			vp.Rules = append(vp.Rules, ops.WorkerAccessRule{SourceSession: r.SourceSession, TargetSession: r.TargetSession,
				Kind: string(r.Kind), VerifiedSource: r.VerifiedSource, Level: string(r.Level), Flags: r.Flags})
		}
		v.Peers = append(v.Peers, vp)
	}
	for _, u := range c.Users {
		vu := ops.WorkerAccessUser{UserID: u.UserID, Name: u.Name, Actions: u.Actions, Keys: make([]ops.WorkerAccessKey, 0, len(u.Keys))}
		for _, k := range u.Keys {
			vu.Keys = append(vu.Keys, ops.WorkerAccessKey{KeyID: k.KeyID, Name: k.Name, Actions: k.Actions, WorkerID: k.WorkerID})
		}
		v.Users = append(v.Users, vu)
	}
	return v
}
