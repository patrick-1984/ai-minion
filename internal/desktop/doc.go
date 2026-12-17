// Package desktop runs one headless RDP connection per Minion child process.
// The Hub and its child use two private, length-bounded pipes. There is no
// listening desktop port. Screen pixels and credentials are transient.
package desktop
