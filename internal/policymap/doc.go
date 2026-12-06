// Package policymap is the access map of a Worker (epic E4, "who can access
// me"): the document the Hub builds for one approved Worker and connection,
// its one canonical encoding, its validation and bounds, its signature with
// the Hub's operational key (purpose policy-map), and the decision a Worker in
// map enforcement makes by it for one request of the Hub.
//
// The map has two parts, as every request has: the devices whose calls may
// reach the Worker (peers, each with the rules of its sessions) and the
// authorities that are not devices (users, each with its live API keys). The
// Worker's own rights on itself are in self. A request is decided by the row
// of its operation in the caller inventory (ops.CallerInventory): only the
// caller classes of that row count, and the result is the map entry of the
// caller intersected with the request's actions. Nothing that the map does not
// name is allowed; a Worker without a map refuses with not_ready.
//
// [Map.View] gives the map in readable form (ops.WorkerAccessMap) for the
// views of "who can access this Worker": `minion worker status` on the Worker
// and the Worker page of the Hub.
//
// The frames that carry the map (policy.map, policy.ack), the welcome member
// enforcement and the bounds are in internal/proto (policy.go). The Hub
// encodes and signs the map it built with this package, and its tests compare
// the decision of the map with its own; the Worker verifies, decodes and
// decides with it. The Hub and the Worker still never import each other.
//
// Owner: security architecture epic E4 (access map), pull request E4-PR2.
package policymap
