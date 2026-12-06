package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/spf13/pflag"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// The Hub client of the op commands and of `minion mcp` (AD-22, Story 6.9).
// With a Hub configured they call it over its REST API with an API key from a
// file; without one they use the Worker's local control socket.

// Flags of the Hub client. There is no flag for the API key on purpose: it is
// read only from the file named by MINION_API_KEY_FILE.
const (
	flagHubURL      = "hub-url"
	flagHubCAFile   = "hub-ca-file"
	flagHubInsecure = "hub-insecure"
	flagHubWorker   = "hub-worker"
	flagHubTLSPin   = "hub-tls-pin"
)

// hubFlagNames maps a client setting to its flag.
var hubFlagNames = map[string]string{
	config.KeyHubURL:      flagHubURL,
	config.KeyHubCAFile:   flagHubCAFile,
	config.KeyHubInsecure: flagHubInsecure,
	config.KeyHubWorker:   flagHubWorker,
	config.KeyHubTLSPin:   flagHubTLSPin,
}

// hubFlagHelp is the one-line help of each flag; the settings carry the
// longer text.
var hubFlagHelp = map[string]string{
	config.KeyHubURL:      "call this Hub over its REST API instead of the local Worker; the API key is read from the file named by " + config.APIKeyFileEnv,
	config.KeyHubCAFile:   "PEM file with the private CA of the Hub's certificate",
	config.KeyHubInsecure: "skip the verification of the Hub's certificate for this client only (warns)",
	config.KeyHubWorker:   "id (UUIDv7) of the Worker that runs operations whose arguments name none (sessions_list, session_create)",
	config.KeyHubTLSPin:   "TLS key pin of the Hub (sha256//..., several separated by \";\"), from \"minion hub identity --words\" on the Hub host; replaces the certificate check",
}

// addHubFlags adds the Hub client flags to fs. A flag that already exists (an
// argument of an op with the same name) is left alone.
func addHubFlags(fs *pflag.FlagSet) {
	for _, key := range []string{config.KeyHubURL, config.KeyHubCAFile, config.KeyHubInsecure, config.KeyHubTLSPin, config.KeyHubWorker} {
		name := hubFlagNames[key]
		if fs.Lookup(name) != nil {
			continue
		}
		s, _ := config.Client.Lookup(key)
		fs.String(name, "", fmt.Sprintf("%s (env %s)", hubFlagHelp[key], s.EnvName()))
		if key == config.KeyHubInsecure {
			fs.Lookup(name).NoOptDefVal = "true"
		}
	}
}

// hubFlags is the [config.FlagSource] of the Hub client flags: only a flag the
// user set is a source, so a flag's empty default never wins over the
// environment.
type hubFlags struct{ fs *pflag.FlagSet }

func (h hubFlags) Lookup(key string) (string, bool, error) {
	name, ok := hubFlagNames[key]
	if !ok || h.fs == nil {
		return "", false, nil
	}
	f := h.fs.Lookup(name)
	if f == nil || !f.Changed {
		return "", false, nil
	}
	return f.Value.String(), true, nil
}

// resolveHubSettings resolves the Hub client settings for one run: flag, then
// environment, then the config file of the Worker's state directory, then the
// default. A config file that cannot be read is an error, not "no Hub": the
// user may have configured the Hub in it, and the command must not run on the
// local Worker instead. When none of them names a Hub, the sign-in of
// `minion login` is used (once its build switch, proto.CLILoginEnabled, is
// on).
func resolveHubSettings(fs *pflag.FlagSet, lookupEnv func(string) (string, bool), load func(stateDir string) (config.FileSource, error)) (config.ClientHub, error) {
	loginFile := ""
	if proto.CLILoginEnabled {
		// Without a configuration directory nobody signed in.
		loginFile, _ = client.DefaultLoginFile()
	}
	return resolveHubSettingsWith(hubFlags{fs: fs}, lookupEnv, load, loginFile)
}

// resolveHubSettingsWith is resolveHubSettings with the flags as a source and
// the login file of `minion login` ("" for none). When no Hub URL and no key
// file is set and loginFile holds a sign-in, its Hub is used with its login
// key: the settings are resolved again with its address, so that the TLS key
// pin saved for that Hub applies, and the insecure switch is refused, because
// the sign-in needs verified TLS. A login file that exists and cannot be read
// is an error, never "no Hub".
func resolveHubSettingsWith(flags config.FlagSource, lookupEnv func(string) (string, bool), load func(stateDir string) (config.FileSource, error), loginFile string) (config.ClientHub, error) {
	var file config.FileSource
	if load != nil {
		base := &config.Resolver{Role: config.ScopeWorker, LookupEnv: lookupEnv}
		f, err := loadConfigFile(base, load)
		if err != nil {
			return config.ClientHub{}, fmt.Errorf("read the config file: %w", err)
		}
		file = f
	}
	resolve := func(flags config.FlagSource) (config.ClientHub, error) {
		return config.ResolveClientHub(&config.Resolver{
			Registry:  config.Client,
			Role:      config.ScopeWorker,
			Flags:     flags,
			File:      file,
			LookupEnv: lookupEnv,
		})
	}
	cfg, err := resolve(flags)
	if err != nil || cfg.Configured() || loginFile == "" {
		return cfg, err
	}
	login, err := client.ReadLogin(loginFile)
	switch {
	case errors.Is(err, client.ErrNotSignedIn):
		return cfg, nil
	case err != nil:
		return config.ClientHub{}, err
	}
	if cfg, err = resolve(withHubURL{flags: flags, url: login.HubURL}); err != nil {
		return config.ClientHub{}, err
	}
	if cfg.Insecure {
		return config.ClientHub{}, errLoginInsecure
	}
	cfg.LoginFile = loginFile
	return cfg, nil
}

// errLoginInsecure refuses the insecure switch for the sign-in of `minion
// login`: its key goes only over TLS whose certificate was verified.
var errLoginInsecure = errors.New("the sign-in of minion login needs verified TLS to the Hub, and hub_insecure (--hub-insecure, MINION_HUB_INSECURE) " +
	"turns the check off: remove it, or trust the Hub's certificate with hub_ca_file (--hub-ca-file, MINION_HUB_CA) or hub_tls_pin (--hub-tls-pin, MINION_HUB_TLS_PIN)")

// withHubURL is a flag source in which the Hub address is url: the address
// of `minion login --server` or of a sign-in. Every other setting comes from
// flags.
type withHubURL struct {
	flags config.FlagSource
	url   string
}

func (w withHubURL) Lookup(key string) (string, bool, error) {
	if key == config.KeyHubURL {
		return w.url, true, nil
	}
	return w.flags.Lookup(key)
}

// hubBackend builds the Hub backend of cfg and sends the permanent warning of
// an insecure client to warn.
func hubBackend(cfg config.ClientHub, warn io.Writer) (client.Backend, error) {
	b, _, err := client.Select(hubConfig(cfg), nil,
		client.WithHubUserAgent("minion/"+version.Get().Version),
		client.WithHubWarn(func(msg string) { _, _ = fmt.Fprintln(warn, msg) }),
		client.WithHubNotice(func(msg string) { _, _ = fmt.Fprintln(warn, "minion: "+msg) }))
	return b, err
}

// hubConfig is the client configuration of the resolved settings cfg.
func hubConfig(cfg config.ClientHub) client.HubConfig {
	return client.HubConfig{URL: cfg.URL, APIKeyFile: cfg.APIKeyFile, LoginFile: cfg.LoginFile, CAFile: cfg.CAFile, Insecure: cfg.Insecure,
		TLSPin: cfg.TLSPin, Worker: cfg.Worker}
}
