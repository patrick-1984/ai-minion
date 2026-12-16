package server

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/updates"
	"github.com/patrick-1984/ai-minion/internal/hub/web"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// updatesModuleOrder runs after the settings (the check reads them live).
const updatesModuleOrder = 37

// releasesAPI is the fixed GitHub API root of the release check: it is not a
// setting, so the check can only ever reach GitHub.
const releasesAPI = "https://api.github.com"

func init() {
	// Live from the start: the settings service takes its snapshot before
	// this module runs, and a live key must never show "pending restart".
	DeclareLiveSetting(config.KeyUpdateCheck)
	DeclareLiveSetting(config.KeyUpdateChannel)
	registerUpdates(DefaultRegistry)
}

func registerUpdates(r *Registry) {
	if err := r.Register("updates", updatesModuleOrder, initUpdates, DeclaresService[*updates.Checker](),
		DeclaresService[*updates.AndroidCatalog](), DeclaresService[*updates.APKCache]()); err != nil {
		panic(err)
	}
}

func initUpdates(_ context.Context, env *Env) error {
	cfg, err := Require[*Config](env)
	if err != nil {
		return err
	}
	settings, err := Require[*SettingsService](env)
	if err != nil {
		return err
	}
	src, err := version.NewGitHubSource(releasesAPI, "minion-hub/"+version.Version)
	if err != nil {
		return err
	}
	src.RestrictToHost("api.github.com")
	// The API list is host-pinned. Asset downloads use the updater's HTTPS
	// client, which can follow GitHub's release-asset redirects.
	assets, err := version.NewGitHubSource(releasesAPI, "minion-hub/"+version.Version)
	if err != nil {
		return err
	}
	cache := filepath.Join(cfg.DataDir, "update-check-cache")
	up := &version.Updater{Source: assets,
		Verifier: version.SigstoreVerifierFactory(version.TUFTrustedRoot{Dir: cache}),
		Cache:    version.Cache{Dir: cache}}
	resolver := settings.Resolver()
	chk := &updates.Checker{
		Source: src, Current: version.Version, Log: cfg.logger(),
		VerifiedManifest: up.VerifiedManifest,
		Interval:         24 * time.Hour, FirstDelay: 2 * time.Minute,
		Setting: func(key string) (string, error) {
			res, err := resolver.Resolve(key)
			return res.Value, err
		},
	}
	if err := Provide(env, chk); err != nil {
		return err
	}
	cat, err := androidCatalog(env, cfg, resolver)
	if err != nil {
		return err
	}
	if err := Provide(env, cat); err != nil {
		return err
	}
	web.SetAndroidCatalog(cat.TargetFor, cat.Status)
	// Add worker serves the verified APK of a standalone release itself
	// (AND-39); only a verified candidate (update_check on) is fetched.
	apkSrc, err := version.NewGitHubSource(releasesAPI, "minion-hub/"+version.Version)
	if err != nil {
		return err
	}
	apkCache := &updates.APKCache{Dir: filepath.Join(cfg.DataDir, "android-apk-cache"), Open: apkSrc.Open}
	if err := Provide(env, apkCache); err != nil {
		return err
	}
	web.SetAndroidAPKSource(apkCache.Get)
	web.SetUpdateSource(func() (string, string, bool) {
		r := chk.Latest()
		// An answer for another channel (just after update_channel changed)
		// is not offered: the next poll checks the new channel.
		if ch, err := resolver.Resolve(config.KeyUpdateChannel); err != nil || ch.Value != r.Channel {
			return "", "", false
		}
		return r.Latest, r.URL, r.Newer
	})
	web.SetPublishedSource(chk.Published)
	web.SetPublishedRecheck(chk.PublishedFresh)
	web.SetWorkerUpdateTarget(chk.WorkerTarget)
	runCtx, cancel := context.WithCancel(context.Background())
	chk.Life = runCtx
	done := make(chan struct{}, 2)
	var started atomic.Bool
	env.OnStart(func(context.Context) error {
		started.Store(true)
		go func() {
			defer func() { done <- struct{}{} }()
			chk.Run(runCtx)
		}()
		go func() {
			defer func() { done <- struct{}{} }()
			cat.Run(runCtx)
		}()
		return nil
	})
	env.OnStop(func(ctx context.Context) error {
		cancel()
		web.SetUpdateSource(nil)
		web.SetPublishedSource(nil)
		web.SetPublishedRecheck(nil)
		web.SetAndroidCatalog(nil, nil)
		web.SetAndroidAPKSource(nil)
		web.SetWorkerUpdateTarget(nil)
		if !started.Load() {
			return nil
		}
		for range 2 {
			select {
			case <-done:
			case <-ctx.Done():
				return fmt.Errorf("the release check did not stop: %w", ctx.Err())
			}
		}
		return nil
	})
	return nil
}

// androidCatalog builds the shared Android catalog (AND-04, AND-39): it lists
// the releases with cached conditional requests (GitHub API only) and
// verifies each APK's signed metadata with the Hub's update cache.
func androidCatalog(env *Env, cfg *Config, resolver *config.Resolver) (*updates.AndroidCatalog, error) {
	list, err := version.NewGitHubSource(releasesAPI, "minion-hub/"+version.Version)
	if err != nil {
		return nil, err
	}
	list.RestrictToHost("api.github.com")
	list.UseConditionalRequests()
	cache := filepath.Join(cfg.DataDir, "update-cache")
	wanted := func() bool { return false }
	if st, err := Require[*store.Store](env); err == nil {
		wanted = func() bool {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			pols, err := autoUpdatePolicies(st.EffectiveWorkerAppUpdates)(ctx)
			return err == nil && len(pols) > 0
		}
	}
	return &updates.AndroidCatalog{
		List: list.Releases,
		Verify: func(ctx context.Context, rels []version.Release, tag string) (version.AndroidMeta, error) {
			src, err := version.NewGitHubSource(releasesAPI, "minion-hub/"+version.Version)
			if err != nil {
				return version.AndroidMeta{}, err
			}
			up := &version.Updater{Source: src,
				Verifier: version.SigstoreVerifierFactory(version.TUFTrustedRoot{Dir: cache}),
				Cache:    version.Cache{Dir: cache}}
			return up.VerifiedAndroid(ctx, rels, tag)
		},
		Setting: func(key string) (string, error) {
			res, err := resolver.Resolve(key)
			return res.Value, err
		},
		Current:    version.Version,
		Embedded:   func() string { return updates.AndroidRelease(version.Version) },
		HubRange:   updates.HubProtoRange(),
		Wanted:     wanted,
		Log:        cfg.logger(),
		Every:      time.Hour,
		Idle:       24 * time.Hour,
		FirstDelay: 30 * time.Second,
		MinRefresh: time.Minute,
	}, nil
}
