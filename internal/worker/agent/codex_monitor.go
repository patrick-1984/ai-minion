package agent

// OpLocalCodexMonitor holds a foreground lease on the private Worker socket.
// This local-only request cannot carry paths, arguments or upstream RPCs.
const OpLocalCodexMonitor = "worker_codex_monitor"
