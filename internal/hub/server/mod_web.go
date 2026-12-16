package server

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/hubid"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/web"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// webModuleOrder places the web module after the modules whose services it
// needs (core, store, auth) and after the modules that serve more specific
// routes, so the catch-all "/" it claims never shadows them.
const webModuleOrder = 80

func init() { registerWeb(DefaultRegistry, web.DefaultRegistry) }

// inspectorContextPurpose names the key the web module derives from the data key for the
// identity context of the session inspector (see store.SecretBox.Derive).
const inspectorContextPurpose = "web/inspector-context/v1"

// registerWeb registers the web UI module in r (Story 3.7). Pages, navigation
// entries and login providers come from wr, which other stories fill from
// their own init functions through web.RegisterPage and the like.
//
// The module also connects the administration pages to the REST operations of
// this Hub (web.SetAdminOps) and gives the onboarding pages the configured
// public URL (web.SetPublicURL). It provides the *web.Server and mounts it on the
// root mux as the catch-all "/": the login page, the change-password page, the
// static assets and every registered page. Routes with a longer pattern, such
// as /auth/login and /api/v1/, win over it.
func registerWeb(r *Registry, wr *web.Registry) {
	err := r.Register("web", webModuleOrder, func(ctx context.Context, env *Env) error {
		return initWeb(ctx, env, wr)
	}, DeclaresService[*web.Server]())
	if err != nil {
		panic(err)
	}
}

func initWeb(_ context.Context, env *Env, wr *web.Registry) error {
	cfg, err := Require[*Config](env)
	if err != nil {
		return err
	}
	nw, err := Require[*Network](env)
	if err != nil {
		return err
	}
	mux, err := Require[*http.ServeMux](env)
	if err != nil {
		return err
	}
	mw, err := Require[*session.Middleware](env)
	if err != nil {
		return err
	}
	st, err := Require[*store.Store](env)
	if err != nil {
		return err
	}
	srv, err := web.New(web.Config{
		Registry: wr,
		Sessions: mw,
		Secure:   func(*http.Request) bool { return session.CookieSecure(nw.PublicURL()) },
		Log:      cfg.logger(),
		// The inspector identity context is stable for an unchanged login across restarts
		// of the Hub: its key comes from the persisted data key, with a purpose of its own.
		ContextKey: st.Box().Derive(inspectorContextPurpose),
	})
	if err != nil {
		return fmt.Errorf("web UI: %w", err)
	}
	if err := Provide(env, srv); err != nil {
		return err
	}
	mux.Handle("/", srv)
	// The administration pages call the operation catalog over the REST
	// pipeline of this Hub, in process, as the signed-in admin. Without this
	// the four admin pages answer 503.
	caller := web.NewHandlerCaller(mux)
	web.SetAdminOps(caller)
	// The onboarding pages put the Hub address into the Worker commands. It
	// must be the configured MINION_PUBLIC_URL, which is what a remote Worker
	// can reach, not the Host header of the browser, which behind a proxy or
	// on a private name is not.
	releaseURL := web.SetPublicURL(func(*http.Request) string { return nw.PublicURL() })
	// The onboarding pages show the Hub fingerprint (the root key) as words
	// and as the 52 characters of the join command. It comes from the atomic
	// snapshot of the identity service: empty while the Hub has no serving
	// root (and in a Hub assembled without the identity module).
	releaseFP := func() {}
	if svc, err := HubIdentity(env); err == nil {
		releaseFP = web.SetHubFingerprint(func() string {
			sn, err := svc.Current()
			if err != nil {
				return ""
			}
			fp, err := identity.FingerprintOf(sn.RootPub)
			if err != nil {
				return ""
			}
			return fp.String()
		})
	}
	// The Add worker page shows a one-line installer that is checked against
	// the digest of install.sh in the signed manifest of this Hub's own release.
	updateCache := filepath.Join(cfg.DataDir, "update-cache")
	settings, err := Require[*SettingsService](env)
	if err != nil {
		return err
	}
	updateSetting := settings.Resolver()
	releaseInstaller := web.SetInstallerSource(func(ctx context.Context, tag string) (version.InstallerInfo, error) {
		// With the update check off the Hub contacts neither GitHub nor
		// Sigstore: the page shows the manual commands.
		if v, err := updateSetting.Resolve(config.KeyUpdateCheck); err != nil || v.Value == "off" {
			return version.InstallerInfo{}, errors.New("the update check is off")
		}
		src, err := version.NewGitHubSource(releasesAPI, "minion-hub/"+version.Version)
		if err != nil {
			return version.InstallerInfo{}, err
		}
		up := &version.Updater{Source: src,
			Verifier: version.SigstoreVerifierFactory(version.TUFTrustedRoot{Dir: updateCache}),
			Cache:    version.Cache{Dir: updateCache}}
		return up.VerifiedInstaller(ctx, tag)
	})
	releaseMon := web.SetMonitoringLevel(monitoringLevelFunc(complianceMonitor(env)))
	// No operation makes an invitation key: the Add worker page makes the
	// one-time keys of small devices, and the Invitations page lists and
	// revokes the keys, with the key service itself (absent in a Hub
	// assembled without the invitations module).
	releaseKeys := func() {}
	releaseProvisioner := func() {}
	// The verified sources of the release the Hub serves to Android:
	// the QR code names them, and so does the answer to a device that
	// asks to become hands-off (workers.SetHandsoffSources).
	androidSources := func(ctx context.Context) (version.AndroidSources, error) {
		if v, err := updateSetting.Resolve(config.KeyUpdateCheck); err != nil || v.Value == "off" {
			return version.AndroidSources{}, errors.New("the update check is off, so the Hub cannot verify the release's APKs")
		}
		tag := web.AndroidReleaseTag()
		if tag == "" {
			return version.AndroidSources{}, errors.New("this Hub build serves no release")
		}
		src, err := version.NewGitHubSource(releasesAPI, "minion-hub/"+version.Version)
		if err != nil {
			return version.AndroidSources{}, err
		}
		up := &version.Updater{Source: src,
			Verifier: version.SigstoreVerifierFactory(version.TUFTrustedRoot{Dir: updateCache}),
			Cache:    version.Cache{Dir: updateCache}}
		return up.VerifiedAndroidSources(ctx, tag)
	}
	workers.SetHandsoffSources(androidSources)
	releaseHandsoffSources := func() { workers.SetHandsoffSources(nil) }
	if inv, err := Require[*workers.Invitations](env); err == nil {
		releaseKeys = web.SetOneTimeKeys(inv)
		// The dedicated-device provisioning QR code (Android controller):
		// the verified sources of the release the Hub serves to Android, a
		// single-use code and binding.
		if st, err := Require[*store.Store](env); err == nil {
			if id, err := Require[*hubid.Service](env); err == nil {
				releaseProvisioner = web.SetControllerProvisioner(&workers.ControllerProvisioner{
					Codes: inv, Store: st,
					Root: func() (ed25519.PublicKey, error) {
						snap, err := id.Current()
						if err != nil {
							return nil, err
						}
						return snap.RootPub, nil
					},
					Sources: androidSources,
				})
			}
		}
	}
	env.OnStop(func(context.Context) error {
		releaseProvisioner()
		releaseHandsoffSources()
		releaseKeys()
		releaseMon()
		releaseInstaller()
		web.DisconnectAdminOps(caller)
		releaseURL()
		releaseFP()
		return nil
	})
	return nil
}
