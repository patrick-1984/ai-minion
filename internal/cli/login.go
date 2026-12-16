package cli

// `minion login` and `minion logout` (epic E8, C11; P10, Q10). A person at the
// command line signs in as a Hub user, as in the browser:
//
//   - `minion login --server <Hub address>` starts the sign-in of a command
//     line at the Hub (POST /api/v1/auth/cli/start, with the host name as the
//     device label), asks on the terminal which identity provider when the
//     Hub offers several (or its Hub page, for a local Hub account; taken
//     when there is no terminal to ask on), shows the address, the code and
//     the QR code that the Hub returned (the provider's device page, or the
//     Hub page /login/cli/{id}) and polls (POST /api/v1/auth/cli/poll) until the
//     person signed in or was refused. The login key and the Hub address go
//     into a private file in the user's configuration directory
//     (client.DefaultLoginFile); the key is never printed. When that file
//     holds a sign-in already, that one key is signed out once the new
//     sign-in has succeeded, exactly as `minion logout` does, and then the
//     new key is written: the command line stays signed in and leaves no key
//     behind that nobody holds. No key of another machine is touched.
//   - The client uses that file when no Hub address is set (--hub-url,
//     MINION_HUB_URL or hub_url in the configuration file) and
//     MINION_API_KEY_FILE is not set (resolveHubSettings).
//   - `minion logout` revokes the key at the Hub, with the key itself, and
//     deletes the file. When the Hub no longer accepts the key, it did not
//     confirm the revocation: an admin may have revoked the key, or its user
//     has no access at the moment and the key works again once access is
//     back. The file is kept then, so that minion logout can be run again.
//
// The sign-in lasts until `minion logout` or until an admin revokes the key
// (Q10). Verified TLS to the Hub is required, as for every Hub call of the
// command line: an https address and a certificate that the system roots, a
// private CA (--hub-ca-file) or a TLS key pin (--hub-tls-pin, or one saved for
// the Hub) accept; the insecure switch is refused.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/qr"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// loginServerFlag names the Hub of `minion login`.
const loginServerFlag = "server"

func init() {
	Register(func(root *cobra.Command) {
		deps := defaultLoginDeps()
		root.AddCommand(newLoginCmd(deps), newLogoutCmd(deps))
	})
}

// loginDeps are the seams of `minion login` and `minion logout`.
type loginDeps struct {
	// file returns the path of the login file.
	file func() (string, error)
	// settings resolves the Hub client settings of cmd for the Hub at
	// hubURL: its TLS settings from the flags, the environment and the
	// config file.
	settings func(cmd *cobra.Command, hubURL string) (config.ClientHub, error)
	// hostname is the name of this device.
	hostname func() (string, error)
	// tty opens the controlling terminal for the choice of a provider.
	tty func() (io.ReadWriteCloser, error)
	// newID returns the request id of a revocation.
	newID func() string
	// now is the clock of the validity that is shown.
	now func() time.Time
	// poll, when set, replaces the pause between two polls that the Hub asks
	// for.
	poll time.Duration
}

func defaultLoginDeps() loginDeps {
	return loginDeps{
		file: client.DefaultLoginFile,
		settings: func(cmd *cobra.Command, hubURL string) (config.ClientHub, error) {
			return resolveHubSettingsWith(withHubURL{flags: hubFlags{fs: cmd.Flags()}, url: hubURL}, os.LookupEnv, loadWorkerConfig, "")
		},
		hostname: os.Hostname,
		tty:      openReplaceTerminal,
		newID:    ops.NewUUIDv7,
		now:      time.Now,
	}
}

// addLoginTLSFlags adds the flags with which the command trusts the Hub's
// certificate; the insecure switch is not one of them.
func addLoginTLSFlags(fs *pflag.FlagSet) {
	for _, key := range []string{config.KeyHubCAFile, config.KeyHubTLSPin} {
		s, _ := config.Client.Lookup(key)
		fs.String(hubFlagNames[key], "", fmt.Sprintf("%s (env %s)", hubFlagHelp[key], s.EnvName()))
	}
}

func newLoginCmd(deps loginDeps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "login --server <Hub address>",
		Short: "Sign this command line in to a Hub as your Hub user",
		Long: "Sign this command line in to a Hub as your Hub user. The command shows an address and a code: sign in there with " +
			"the Hub's identity provider (on any device), or confirm the code on the Hub page in a browser that is signed in to " +
			"the Hub. The Hub then gives this command line a login key with your own rights, which is kept in a private file of " +
			"your configuration directory and never shown. Commands and minion mcp use it when no Hub address is set (--hub-url, " +
			"MINION_HUB_URL or hub_url in the configuration file) and MINION_API_KEY_FILE is not set. The sign-in lasts until minion logout, or until the key is revoked on the Hub's " +
			"API keys page; signing in again ends the earlier sign-in of this command line.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runLogin(cmd, deps) },
	}
	cmd.Flags().String(loginServerFlag, "", "address of the Hub (https://...)")
	addLoginTLSFlags(cmd.Flags())
	return cmd
}

func newLogoutCmd(deps loginDeps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Sign this command line out of its Hub",
		Long: "Sign this command line out of the Hub that minion login signed it in to: the login key is revoked at the Hub " +
			"and its file is deleted.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runLogout(cmd, deps) },
	}
	addLoginTLSFlags(cmd.Flags())
	return cmd
}

// errHubWithoutLogin is the answer of a Hub that predates `minion login`.
var errHubWithoutLogin = errors.New("this Hub does not offer minion login: it must be updated first. Until then use an API key " +
	"from the Hub's API keys page in the file named by MINION_API_KEY_FILE, as before")

// errNoLoginProvider is the end of the input at the provider choice.
var errNoLoginProvider = errors.New("no identity provider was chosen; nothing was signed in")

// signInHub returns the backend of the sign-in at the Hub at hubURL, with
// the TLS settings of cmd, and the Hub's address. Verified TLS is required.
func (d loginDeps) signInHub(cmd *cobra.Command, hubURL string) (*client.HubBackend, string, error) {
	cfg, err := d.settings(cmd, hubURL)
	if err != nil {
		return nil, "", fmt.Errorf("configure the Hub backend: %w", err)
	}
	if cfg.Insecure {
		return nil, "", errLoginInsecure
	}
	if u, err := url.Parse(cfg.URL); err != nil || !strings.EqualFold(u.Scheme, "https") {
		return nil, "", errors.New("minion login needs the https:// address of the Hub: the sign-in needs verified TLS")
	}
	cfg.APIKeyFile, cfg.LoginFile, cfg.Worker = "", "", ""
	b, err := client.NewHubSignIn(hubConfig(cfg), client.WithHubUserAgent("minion/"+version.Get().Version))
	if err != nil {
		return nil, "", fmt.Errorf("configure the Hub backend: %w", err)
	}
	return b, cfg.URL, nil
}

// loginRun is one run of `minion login`.
type loginRun struct {
	deps   loginDeps
	out    io.Writer
	hub    *client.HubBackend
	hubURL string
	// shown is the sign-in shown last.
	shown *api.CLISignInView
}

func (l *loginRun) printf(format string, a ...any) { _, _ = fmt.Fprintf(l.out, format, a...) }

// hubLabel is a Hub address as messages show it.
func hubLabel(u string) string { return proto.SafeText(u, 2048) }

func runLogin(cmd *cobra.Command, deps loginDeps) error {
	server, _ := cmd.Flags().GetString(loginServerFlag)
	if server = strings.TrimSpace(server); server == "" {
		return errors.New("give the address of the Hub: minion login --server https://hub.example")
	}
	path, err := deps.file()
	if err != nil {
		return err
	}
	// A sign-in that is there but cannot be read could not be signed out:
	// stop before the Hub makes a new key.
	if _, err := client.ReadLogin(path); err != nil && !errors.Is(err, client.ErrNotSignedIn) {
		return fmt.Errorf("%w; fix or delete it, then sign in again", err)
	}
	hub, hubURL, err := deps.signInHub(cmd, server)
	if err != nil {
		return err
	}
	defer hub.Close()
	l := &loginRun{deps: deps, out: cmd.OutOrStdout(), hub: hub, hubURL: hubURL}
	ctx := cmd.Context()
	start, err := l.start(ctx)
	if err != nil {
		return err
	}
	done, err := l.await(ctx, start)
	if err != nil {
		return err
	}
	return l.finish(cmd, path, done)
}

// start opens the sign-in, with the provider the person chooses when the
// Hub offers several.
func (l *loginRun) start(ctx context.Context) (api.CLISignInStartResult, error) {
	args := api.CLISignInStartArgs{DeviceLabel: deviceLabel(l.deps.hostname)}
	var res api.CLISignInStartResult
	err := l.hub.PostAuth(ctx, api.CLISignInStartPath, args, &res)
	if err != nil && proto.CodeOf(err) == proto.CodeNotFound {
		return res, errHubWithoutLogin
	}
	if err == nil && res.State == api.CLISignInChooseProvider && len(res.Providers) > 0 {
		if args.ProviderID, args.HubPage, err = l.choose(ctx, res.Providers, res.HubPage); err != nil {
			return res, err
		}
		res = api.CLISignInStartResult{}
		err = l.hub.PostAuth(ctx, api.CLISignInStartPath, args, &res)
	}
	switch {
	case err != nil:
		return res, fmt.Errorf("start the sign-in at %s: %w", hubLabel(l.hubURL), err)
	case res.State != api.CLISignInPending || res.ID == "" || res.Secret == "" || res.SignIn == nil:
		return res, fmt.Errorf("%w: the Hub's answer to the sign-in is not one this command line knows", client.ErrProtocol)
	}
	return res, nil
}

// choose asks on the terminal which of the providers ps to sign in with,
// or the Hub page when the Hub offers it (hubPage): the provider's id, or
// true for the Hub page. Without a terminal it takes the Hub page when the Hub
// offers it.
func (l *loginRun) choose(ctx context.Context, ps []api.CLISignInProvider, hubPage bool) (string, bool, error) {
	names := make([]string, 0, len(ps))
	for _, p := range ps {
		names = append(names, proto.SafeText(p.Name, 128))
	}
	tty, err := l.deps.tty()
	if err != nil && hubPage {
		l.printf("This Hub offers several identity providers (%s); without a terminal to choose one on, "+
			"this sign-in uses the Hub page (run minion login in a terminal to choose a provider).\n", strings.Join(names, ", "))
		return "", true, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("this Hub offers several identity providers (%s), and there is no terminal to choose one on; "+
			"run minion login in a terminal", strings.Join(names, ", "))
	}
	defer func() { _ = tty.Close() }()
	n := len(ps)
	if hubPage {
		n++
	}
	_, _ = fmt.Fprintf(tty, "This Hub offers several identity providers. Sign in with:\n")
	for i, name := range names {
		_, _ = fmt.Fprintf(tty, "  %d  %s\n", i+1, name)
	}
	if hubPage {
		_, _ = fmt.Fprintf(tty, "  %d  Hub account (confirm on a Hub page)\n", n)
	}
	for {
		_, _ = fmt.Fprintf(tty, "Choice [1-%d]: ", n)
		line, err := readTTYAnswer(ctx, tty, errNoLoginProvider)
		if err != nil {
			return "", false, err
		}
		c, err := strconv.Atoi(strings.TrimSpace(line))
		switch {
		case err != nil || c < 1 || c > n:
			_, _ = fmt.Fprintf(tty, "Type a number from 1 to %d.\n", n)
			continue
		case c > len(ps):
			return "", true, nil
		}
		return ps[c-1].ID, false, nil
	}
}

// interval is the pause before the next poll: the one the Hub asks for.
func (l *loginRun) interval(seconds int) time.Duration {
	switch {
	case l.deps.poll > 0:
		return l.deps.poll
	case seconds < 1:
		return api.CLIPollInterval
	}
	return time.Duration(seconds) * time.Second
}

// await shows the sign-in and polls it until the person signed in (the
// answer with the login key) or the sign-in ended.
func (l *loginRun) await(ctx context.Context, start api.CLISignInStartResult) (api.CLISignInPollResult, error) {
	if err := l.show(start.SignIn); err != nil {
		return api.CLISignInPollResult{}, err
	}
	every := l.interval(start.Interval)
	timer := time.NewTimer(every)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return api.CLISignInPollResult{}, ctx.Err()
		case <-timer.C:
		}
		var p api.CLISignInPollResult
		err := l.hub.PostAuth(ctx, api.CLISignInPollPath, api.CLISignInPollArgs{ID: start.ID, Secret: start.Secret}, &p)
		switch {
		case err != nil && proto.CodeOf(err) == proto.CodeNotFound:
			return p, errors.New("the sign-in ended before it was completed (it expired, or the Hub restarted); nothing was signed in: run minion login again")
		case err != nil && proto.CodeOf(err) == proto.CodeRateLimited:
		case err != nil:
			return p, fmt.Errorf("ask the Hub for the sign-in: %w", err)
		case p.State == api.CLISignInPending:
			if p.SignIn != nil {
				if err := l.show(p.SignIn); err != nil {
					return p, err
				}
			}
			if p.Interval > 0 {
				every = l.interval(p.Interval)
			}
		case p.State == api.CLISignInRefused:
			why := proto.SafeText(p.Message, 512)
			if why == "" {
				why = proto.SafeText(p.Reason, 64)
			}
			return p, fmt.Errorf("the sign-in was refused: %s", why)
		case p.State == api.CLISignInSignedIn:
			return p, nil
		default:
			return p, fmt.Errorf("%w: the Hub's answer to the sign-in is not one this command line knows", client.ErrProtocol)
		}
		timer.Reset(every)
	}
}

// show prints the sign-in v when it is not the one shown last: the address
// and the code, the QR code of the address, and how long the code is valid.
func (l *loginRun) show(v *api.CLISignInView) error {
	prev := l.shown
	if prev != nil && sameSignInView(*prev, *v) {
		return nil
	}
	shown := *v
	l.shown = &shown
	hub := hubLabel(l.hubURL)
	var address, code, qrText string
	switch v.Method {
	case api.CLISignInDevice:
		address, code, qrText = v.VerificationURI, v.UserCode, v.VerificationURI
		if v.VerificationURIComplete != "" {
			qrText = v.VerificationURIComplete
		}
		l.printf("Sign in to use %s from this command line.\nOpen this address in a browser on any device and enter the code:\n\n", hub)
	case api.CLISignInPage:
		address, code, qrText = v.URL, v.Code, v.URL
		if prev != nil && prev.Method == api.CLISignInDevice {
			l.printf("The sign-in at the identity provider's device page did not work; sign in on a Hub page instead.\n")
		}
		l.printf("Sign in to use %s from this command line.\nOpen this address in a browser that is signed in to the Hub, "+
			"and enter the code there:\n\n", hub)
	default:
		return fmt.Errorf("%w: the Hub asks for a sign-in this command line does not know; update minion", client.ErrProtocol)
	}
	l.printf("    %s          code: %s\n\n", proto.SafeText(address, 2048), proto.SafeText(code, 64))
	if v.Method == api.CLISignInDevice && v.PageURL != "" && v.PageCode != "" {
		l.printf("Hub account without the identity provider? Open %s in a browser signed in to the Hub and enter the code %s there.\n\n",
			proto.SafeText(v.PageURL, 2048), proto.SafeText(v.PageCode, 64))
	}
	if c, err := qr.Encode(qrText); err == nil {
		l.printf("%s\n", c.Terminal())
	}
	switch m := int((time.Time(v.ExpiresAt).Sub(l.deps.now()) + time.Minute - 1) / time.Minute); {
	case m > 1:
		l.printf("Waiting for the sign-in (the code is valid for %d minutes)...\n", m)
	case m == 1:
		l.printf("Waiting for the sign-in (the code is valid for 1 minute)...\n")
	default:
		l.printf("Waiting for the sign-in...\n")
	}
	return nil
}

// sameSignInView reports whether a and b show the same sign-in.
func sameSignInView(a, b api.CLISignInView) bool {
	return a.Method == b.Method && a.VerificationURI == b.VerificationURI && a.VerificationURIComplete == b.VerificationURIComplete &&
		a.UserCode == b.UserCode && a.URL == b.URL && a.Code == b.Code && a.PageURL == b.PageURL && a.PageCode == b.PageCode
}

// finish keeps the sign-in of the answer p. The sign-in that the login file
// holds already is signed out first, as `minion logout` does, and then the
// new one is written. When either fails, the new key is revoked again, so
// that no key stays valid that nobody holds.
func (l *loginRun) finish(cmd *cobra.Command, path string, p api.CLISignInPollResult) error {
	login := client.Login{HubURL: l.hubURL, KeyID: p.KeyID, Key: p.Key}
	undo := func(cause error) error {
		if err := l.hub.SignOut(cmd.Context(), login, l.deps.newID()); err != nil {
			return fmt.Errorf("%w. The new login key could not be revoked either (%v): revoke it on the API keys page of %s", cause, err, hubLabel(l.hubURL))
		}
		return fmt.Errorf("%w. The new sign-in was undone", cause)
	}
	release, err := lockLoginFile(path, true)
	if err != nil {
		return undo(err)
	}
	defer release()
	old, err := client.ReadLogin(path)
	switch {
	case errors.Is(err, client.ErrNotSignedIn):
	case err != nil:
		return undo(fmt.Errorf("%w; fix or delete it, then sign in again", err))
	default:
		// The TLS flags of this command name the trust of the new Hub: the
		// earlier sign-in at another Hub is signed out with the trust saved
		// for it (environment, configuration), never with those flags.
		outCmd := cmd
		if !sameLoginHub(old.HubURL, l.hubURL) {
			outCmd = &cobra.Command{}
			outCmd.SetContext(cmd.Context())
		}
		if _, err := signOut(outCmd, l.deps, old); err != nil {
			return undo(fmt.Errorf("the earlier sign-in of this command line, at %s, could not be ended: %w. To sign out of this computer only, "+
				"delete %s (its key then stays valid until it is revoked on the Hub's API keys page), then sign in again", hubLabel(old.HubURL), err, path))
		}
	}
	if err := client.WriteLogin(path, login); err != nil {
		return undo(fmt.Errorf("save the sign-in in %s: %w", path, err))
	}
	l.printf("Signed in to %s as %s. The sign-in is kept in %s until minion logout.\n", hubLabel(l.hubURL), proto.SafeText(p.Username, 255), path)
	return nil
}

// sameLoginHub reports whether a and b address the same Hub API as the client
// uses it: scheme and host compared without letter case, a default port
// dropped, and the path without trailing slashes (a base path is kept, so
// two Hubs under different paths stay apart).
func sameLoginHub(a, b string) bool {
	norm := func(raw string) (string, bool) {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Host == "" {
			return "", false
		}
		scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
		if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
			port = ""
		}
		if port != "" {
			host = net.JoinHostPort(host, port)
		} else if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		return scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/"), true
	}
	na, okA := norm(a)
	nb, okB := norm(b)
	return okA && okB && na == nb
}

// signOut revokes the login key of the sign-in l at its Hub, with the key
// itself. It reports whether the Hub had ended the sign-in already: it no
// longer accepts the key (an admin revoked it, or its user was deactivated).
func signOut(cmd *cobra.Command, deps loginDeps, l client.Login) (ended bool, err error) {
	hub, _, err := deps.signInHub(cmd, l.HubURL)
	if err != nil {
		return false, err
	}
	defer hub.Close()
	err = hub.SignOut(cmd.Context(), l, deps.newID())
	if err != nil && proto.CodeOf(err) == proto.CodeUnauthenticated {
		return true, nil
	}
	return false, err
}

func runLogout(cmd *cobra.Command, deps loginDeps) error {
	out := cmd.OutOrStdout()
	path, err := deps.file()
	if err != nil {
		return err
	}
	release, err := lockLoginFile(path, false)
	if err != nil {
		return err
	}
	defer release()
	l, err := client.ReadLogin(path)
	switch {
	case errors.Is(err, client.ErrNotSignedIn):
		_, _ = fmt.Fprintln(out, "This command line is not signed in.")
		return nil
	case err != nil:
		return fmt.Errorf("%w; to sign out of this computer only, delete it (its key then stays valid until it is revoked on the Hub's API keys page)", err)
	}
	ended, err := signOut(cmd, deps, l)
	if err != nil {
		return fmt.Errorf("sign out at %s: %w. %s is kept, so that minion logout can be tried again; to sign out of this computer only, "+
			"delete it (its key then stays valid until it is revoked on the Hub's API keys page)", hubLabel(l.HubURL), err, path)
	}
	if ended {
		// The Hub answers alike for a revoked key and for a key whose user
		// has no access at the moment, which works again once access is
		// back: the revocation is not confirmed, and the file is kept.
		return fmt.Errorf("%s did not confirm the revocation: it no longer accepts this login key. Either the key was revoked "+
			"(on the Hub's API keys page), or your account has no access at the moment, and the key works again once access is back. "+
			"%s is kept: run minion logout again once your access is back, or, if the key is listed as revoked on the API keys page, "+
			"delete the file", hubLabel(l.HubURL), path)
	}
	if err := client.RemoveLogin(path); err != nil {
		return fmt.Errorf("the login key was revoked at %s, but %s could not be deleted: %w", hubLabel(l.HubURL), path, err)
	}
	_, _ = fmt.Fprintf(out, "Signed out of %s.\n", hubLabel(l.HubURL))
	return nil
}

// deviceLabel is the label of this device for its login key: the host name
// as one line of at most ops.MaxAPIKeyNameLen bytes, or "minion" when the OS
// reports none.
func deviceLabel(hostname func() (string, error)) string {
	h, err := hostname()
	if err != nil {
		h = ""
	}
	r := []rune(strings.TrimSpace(h))
	if len(r) > ops.MaxAPIKeyNameLen {
		r = r[:ops.MaxAPIKeyNameLen]
	}
	s := proto.SafeText(string(r), ops.MaxAPIKeyNameLen)
	for len(s) > ops.MaxAPIKeyNameLen {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	if s = strings.TrimSpace(s); s == "" {
		return "minion"
	}
	return s
}
