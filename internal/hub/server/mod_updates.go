package server

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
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
	if err := r.Register("updates", updatesModuleOrder, initUpdates, DeclaresService[*updates.Checker]()); err != nil {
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
	done := make(chan struct{})
	var started atomic.Bool
	env.OnStart(func(context.Context) error {
		started.Store(true)
		go func() {
			defer close(done)
			chk.Run(runCtx)
		}()
		return nil
	})
	env.OnStop(func(ctx context.Context) error {
		cancel()
		web.SetUpdateSource(nil)
		web.SetPublishedSource(nil)
		web.SetPublishedRecheck(nil)
		web.SetWorkerUpdateTarget(nil)
		if !started.Load() {
			return nil
		}
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return fmt.Errorf("the release check did not stop: %w", ctx.Err())
		}
	})
	return nil
}
