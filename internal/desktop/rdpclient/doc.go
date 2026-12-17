// Package rdpclient provides the protocol side of a Minion desktop connection.
// A Client and its callbacks run on one session goroutine. The connection
// context may be cancelled from another goroutine.
package rdpclient
