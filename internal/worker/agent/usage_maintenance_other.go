//go:build !linux || android

package agent

func (*Executor) registerUsageMaintenance() {}
