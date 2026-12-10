// Package accessconv checks the conversion of the master sessions into
// session grants (v0.34.0, one access model, DESIGN section 3.2) before it
// commits.
//
// [Check] runs inside the one write transaction of store.ConvertAccess, as
// pure computation on what the conversion read and wrote: for every
// nomination it decides, with the real authz evaluator, what the master
// reaches under the old rules and what its converted grants reach, on every
// Worker and on every session the stored rows name (plus one they do not),
// under the stated assumption that every named session is shared and is the
// terminal it was named for and every Worker is connected. Any difference
// outside the listed ones (E4: a Worker listed for discovery; E6: the own
// Worker of a v0.8 limit) fails the check, and so does an access map that
// would not fit its size limit. A failed check rolls the conversion back and
// the database stays on the old rules.
//
// Owner: Story access-unify (v0.34.0).
package accessconv
