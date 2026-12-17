//go:build !linux || android

package agent

import "context"

// ActiveUsageProfiles is unavailable without Linux process metadata.
func (*Executor) ActiveUsageProfiles(context.Context) ([]ClaudeUsageProfile, []string) {
	return nil, nil
}

func sessionUsageProfile(string, []string) string { return "" }
