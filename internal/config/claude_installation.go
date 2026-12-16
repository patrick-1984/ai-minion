package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// One Worker per installation of the Claude app plugin (SCOPE revisions 2-6,
// Astra list item 4). The plugin's launcher names the state folder
// ~/.minion-claude-app. Claude Code gives every plugin installation its own
// data folder (CLAUDE_PLUGIN_DATA, kept across plugin updates); its path
// identifies the installation. The first installation that starts keeps
// ~/.minion-claude-app, so the Worker that exists there today keeps its key
// and its enrollment; every other installation of the same OS user gets a
// folder of its own next to it, ~/.minion-claude-app-<12 hex digits>, and so
// a Worker with its own key and name. An app that names no data folder of
// this plugin (Claude Desktop) is one installation too, recorded as
// [claudeUnidentified]: it takes ~/.minion-claude-app when no installation
// has it, and otherwise has the folder ~/.minion-claude-app-unidentified, so
// two installations never share a key.

// ClaudeInstallationFile is the file in the state folder that names the
// installation it belongs to (the SHA-256 of its data folder's path).
const ClaudeInstallationFile = "installation"

// claudePluginName is the name of the plugin whose data folder identifies an
// installation: Claude Code names the folder <plugin>-<marketplace>. A data
// folder of another plugin, inherited through the environment, is not this
// installation's.
const claudePluginName = "minion-app"

// claudeInstallationSuffix is the number of hex digits that name the folder
// of a further installation.
const claudeInstallationSuffix = 12

// claudeUnidentified records, and names the folder of, the installation of
// an app that names no data folder of this plugin.
const claudeUnidentified = "unidentified"

// IsClaudeStateDir reports whether dir is named as the state folder of a
// Claude app installation: [ClaudeStateDirName], or that name, a hyphen and
// the hex digits of a further installation or [claudeUnidentified].
func IsClaudeStateDir(dir string) bool {
	base := filepath.Base(filepath.Clean(dir))
	if base == ClaudeStateDirName {
		return true
	}
	rest, ok := strings.CutPrefix(base, ClaudeStateDirName+"-")
	if ok && rest == claudeUnidentified {
		return true
	}
	if !ok || len(rest) != claudeInstallationSuffix {
		return false
	}
	_, err := hex.DecodeString(rest)
	return err == nil && strings.ToLower(rest) == rest
}

// ClaudeInstallationStateDir returns the state folder of the installation
// whose plugin data folder is pluginData, given the folder base the launcher
// names. The installation that base records is the one that keeps base;
// base records the first installation that starts (an existing Worker there
// stays the Worker of that installation), and every other installation gets
// base-<12 hex digits>, or base-unidentified without a data folder of this
// plugin. An installation that has that folder keeps it, also when base
// records no installation any more.
func ClaudeInstallationStateDir(base, pluginData string) (string, error) {
	key := claudeInstallationKey(pluginData)
	own := base + "-" + claudeUnidentified
	if key == "" {
		key = claudeUnidentified
	} else {
		own = base + "-" + key[:claudeInstallationSuffix]
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return "", fmt.Errorf("create the state folder %s: %w", base, err)
	}
	claim := filepath.Join(base, ClaudeInstallationFile)
	owner, err := readClaudeInstallation(claim)
	if errors.Is(err, fs.ErrNotExist) {
		if _, serr := os.Lstat(own); serr == nil {
			// This installation has its own folder already (the record in
			// base was deleted with the rest of base): it keeps it.
			return own, nil
		}
		// The first installation that starts takes base; of two that start
		// at once, the one whose file is linked first does. The file is
		// complete before it has its name, so a reader never sees it empty.
		var won bool
		if won, err = recordClaudeInstallation(base, claim, key); err != nil {
			return "", fmt.Errorf("record the installation of %s: %w", base, err)
		}
		if won {
			return base, nil
		}
		owner, err = readClaudeInstallation(claim)
	}
	if err != nil {
		return "", fmt.Errorf("read the installation of %s: %w", base, err)
	}
	if owner == key {
		return base, nil
	}
	return own, nil
}

// recordClaudeInstallation writes key to the file claim unless it exists. It
// reports whether this call wrote it.
func recordClaudeInstallation(base, claim, key string) (bool, error) {
	f, err := os.CreateTemp(base, "."+ClaudeInstallationFile+"-*")
	if err != nil {
		return false, err
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }()
	_, werr := f.WriteString(key + "\n")
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return false, werr
	}
	if err := os.Link(tmp, claim); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// readClaudeInstallation reads the installation a state folder records.
func readClaudeInstallation(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

// claudeInstallationKey is the SHA-256 (hex) of the path of the plugin's data
// folder, or "" when pluginData is not a data folder of this plugin.
func claudeInstallationKey(pluginData string) string {
	p := strings.TrimSpace(pluginData)
	if p == "" || !filepath.IsAbs(p) {
		return ""
	}
	p = filepath.Clean(p)
	name := filepath.Base(p)
	if name != claudePluginName && !strings.HasPrefix(name, claudePluginName+"-") {
		return ""
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		// Paths that differ only in case name the same folder there.
		p = strings.ToLower(p)
	}
	sum := sha256.Sum256([]byte(p))
	return hex.EncodeToString(sum[:])
}
