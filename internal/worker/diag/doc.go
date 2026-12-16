// Package diag is the Worker's diagnostics journal (Android hands-off plan,
// AND-08 and AND-10, contract C3) and the reader of the Android app's device
// status (contract C2).
//
// The journal lives under <state>/diag/. The Worker appends its own records
// (connection generations, planned closes, transport and probe failures,
// network changes, process start) to worker-events.jsonl; the Android app
// appends its lifecycle, power, package, pause, recovery and exit records to
// app-events.jsonl. Both are bounded: a file is rotated to its ".1" copy by
// size and by age, so the two files of each source cover the last hour across
// process death within a fixed number of bytes. Every record is redacted
// (Redact) before it is written or served: no terminal content, keystrokes,
// codes, credentials, URLs with secrets or private paths.
//
// Files of this package:
//
//   - journal.go: [Journal], appending, rotation, reading and purge;
//   - redact.go: [Redact] and the code checks of a record;
//   - ident.go: the boot id and the process start of the records;
//   - replay.go: the state of the replay of the journal tail to the Hub;
//   - device.go: [ReadAndroidStatus] and [Watcher], the device status of C2.
package diag
