//go:build !linux || android

package agent

import "context"

// ActiveUsageProfiles is unavailable without Linux process metadata.
func (*Executor) ActiveUsageProfiles(context.Context) ([]ClaudeUsageProfile, []string) {
	return nil, nil
}

func (*Executor) activeUsageProfiles(context.Context) ([]ClaudeUsageProfile, []codexUsageProfile) {
	return nil, nil
}

func sessionUsageProfile(string, []string) string { return "" }

func ClaudeQuotaScope(int, string, string, string, int64) string { return "" }

func (monitorProcess) claudeQuotaScope(string, int64) string { return "" }
