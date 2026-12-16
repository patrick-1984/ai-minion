package updates

// The shared Android catalog (AND-04, AND-39): the one cached answer to
// "which Android build may this Hub send". A Hub image only knows the Android
// build it was built with (AndroidRelease); the catalog lists the published
// releases (cached conditional requests), verifies the signed metadata of
// each APK once (version.Updater.VerifiedAndroid, never the APK itself) and
// keeps the verified, compatible builds in the Hub's channel. Every path that
// needs an Android target — the automatic updates, the Update button, Update
// all outdated, the pages and Add worker — asks [AndroidCatalog.Target], so
// they all agree.
//
// It refreshes at startup, when the channel or the check setting changes, and
// at most hourly while an Android Worker is set to Automatic (otherwise once
// a day, like the Hub's own release check), always subject to update_check
// and a cooldown. With update_check off it contacts nothing and the image's
// own Android build stays the target of an explicit Update.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/version"
)

// AndroidCandidate is one verified Android build the Hub may send.
type AndroidCandidate struct {
	// Tag is the exact release sent to the Worker (the download tag).
	Tag string
	// Build is the Android build the APK holds ("vX.Y.Z"); VersionCode its
	// Android versionCode.
	Build       string
	VersionCode int64
	// Asset and SHA256 are the APK file and its signed digest in Tag.
	Asset, SHA256 string
	Size          int64
	// APKOnly is true for an "android-vX.Y.Z" release.
	APKOnly bool
	// ChecksumsSHA256 is the digest of the signed checksums.txt of Tag;
	// InstallerSHA256 the signed digest of android.sh in a full release that
	// has one (Add worker).
	ChecksumsSHA256, InstallerSHA256 string
	// Channel is the channel the candidate was found in.
	Channel string
	// Compatible is false when no Worker can install it from this Hub;
	// Reason says exactly why.
	Compatible bool
	Reason     string
	// Carried is true when the APK is available only as a carried copy in a
	// newer release (Tag is that release, Build the original build). Only a
	// Worker that announces self.update.component.v1, or a fresh ADB
	// install, can install it; CarriedReason says why another cannot.
	Carried       bool
	CarriedReason string
	CheckedAt     time.Time
}

// AndroidTarget is the answer of [AndroidCatalog.Target] for one Worker.
type AndroidTarget struct {
	// Tag is the exact release to send and Build the Android build it
	// installs; both empty when nothing is sent (Reason says why).
	Tag, Build string
	// Verified is true when the target comes from the verified catalog;
	// false for the image's own Android build (update_check off, or the
	// catalog has not answered yet), which only an explicit Update sends.
	Verified bool
	// Candidate is the catalog entry of a verified target.
	Candidate AndroidCandidate
	// Carried is true when Tag is a carrying release of Build: the Worker
	// is then sent Build as well (self.update.component.v1).
	Carried bool
	// Reason says why nothing is sent ("up to date", an incompatible build)
	// or where an unverified target comes from.
	Reason string
}

// AndroidStatus is what the catalog reports about itself.
type AndroidStatus struct {
	// Off is true while update_check is off.
	Off bool
	// Channel is the channel of the last answer.
	Channel string
	// LastSuccess is the last successful listing, LastAttempt the last try
	// and NextAttempt the next scheduled one.
	LastSuccess, LastAttempt, NextAttempt time.Time
	// Reason is the error of the last attempt, why the catalog does not
	// look, or why the last answer is incomplete; empty after a complete
	// answer.
	Reason string
	// Incomplete is true when the last listing worked but the signed
	// metadata of some release could not be fetched for a passing reason (or
	// waits for the next check): "up to date" is then not confirmed.
	Incomplete bool
}

// AndroidCatalog is the shared, cached Android candidate resolver.
type AndroidCatalog struct {
	// List lists the releases (a GitHubSource with conditional requests).
	List func(ctx context.Context) ([]version.Release, error)
	// Verify verifies the signed metadata of one release's APK
	// (version.Updater.VerifiedAndroid).
	Verify func(ctx context.Context, releases []version.Release, tag string) (version.AndroidMeta, error)
	// Setting resolves a Hub setting live.
	Setting func(key string) (string, error)
	// Current is the running Hub version; Embedded the Android build of its
	// image (AndroidRelease).
	Current  string
	Embedded func() string
	// HubRange is the protocol range of this Hub.
	HubRange version.ProtoRange
	// Wanted reports whether an Android Worker is set to Automatic: the
	// catalog then refreshes hourly instead of daily.
	Wanted func() bool
	Log    *slog.Logger
	// Every is the refresh interval while Wanted (1 h), Idle without (24 h),
	// FirstDelay the wait after start, Poll how often the settings are
	// compared, MinRefresh the cooldown between two listings.
	Every, Idle, FirstDelay, Poll, MinRefresh time.Duration
	// Now is the clock (time.Now when nil).
	Now func() time.Time

	runMu  sync.Mutex
	lastAt time.Time

	mu       sync.RWMutex
	cands    []AndroidCandidate // newest build first
	listed   bool               // cands is a successful answer for status.Channel
	status   AndroidStatus
	verified map[string]verifiedMeta
}

type verifiedMeta struct {
	meta version.AndroidMeta
	err  error
	// key fingerprints the release assets the answer was made from; at is
	// when it was made (a failure expires after failedTTL).
	key string
	at  time.Time
}

// failedTTL is how long a release whose signed metadata did not verify for
// a lasting reason stays skipped; a passing failure (network, HTTP 5xx or
// 429) is tried again at the next refresh.
const failedTTL = 6 * time.Hour

// assetKey fingerprints the assets of rel (and of the base of an APK-only
// release) that its verified metadata depends on: a change of any of them
// verifies the release again.
func assetKey(rels []version.Release, rel version.Release, v version.SemVer, apkOnly bool) string {
	var b strings.Builder
	add := func(r version.Release, names ...string) {
		b.WriteString(r.Tag + "|")
		for _, n := range names {
			a, _ := r.Asset(n)
			fmt.Fprintf(&b, "%s=%s:%d|", n, a.URL, a.Size)
		}
	}
	add(rel, version.ChecksumsAsset, version.BundleName(version.ChecksumsAsset), version.ManifestAsset,
		version.BundleName(version.ManifestAsset), version.APKAssetName(v), version.AndroidInstallerAsset)
	if apkOnly {
		if base, ok := apkBaseOf(rels, v); ok {
			add(base, version.ChecksumsAsset, version.BundleName(version.ChecksumsAsset), version.ManifestAsset,
				version.BundleName(version.ManifestAsset))
		}
	}
	return b.String()
}

// apkBaseOf is the base release of an APK-only release of version v: the
// newest published final full release vX.Y.Z' with Z' <= Z (as the Worker
// and version.VerifiedAndroid choose it).
func apkBaseOf(rels []version.Release, v version.SemVer) (version.Release, bool) {
	var best version.Release
	var bestVer version.SemVer
	found := false
	for _, r := range rels {
		if r.Draft || r.Prerelease {
			continue
		}
		rv, err := version.ParseVersion(r.Tag)
		if err != nil || rv.String() != r.Tag || rv.IsPrerelease() || rv.Major != v.Major || rv.Minor != v.Minor || rv.Compare(v) > 0 {
			continue
		}
		if !found || rv.Compare(bestVer) > 0 {
			best, bestVer, found = r, rv, true
		}
	}
	return best, found
}

// maxVerify bounds how many releases one refresh verifies for the first
// time (each needs a few small downloads and two signature checks).
const maxVerify = 12

func (c *AndroidCatalog) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *AndroidCatalog) log() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.New(slog.DiscardHandler)
}

// HubProtoRange is the protocol range this Hub build accepts.
func HubProtoRange() version.ProtoRange {
	r := proto.SupportedRange(proto.Current)
	return version.ProtoRange{
		Min: version.ProtoVersion{Major: r.Min.Major, Minor: r.Min.Minor},
		Max: version.ProtoVersion{Major: r.Max.Major, Minor: r.Max.Minor},
	}
}

// Status returns the catalog's own state.
func (c *AndroidCatalog) Status() AndroidStatus {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.status
}

// Candidates returns the verified candidates of the last answer, newest
// build first.
func (c *AndroidCatalog) Candidates() []AndroidCandidate {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]AndroidCandidate(nil), c.cands...)
}

// Target returns what to send to an Android Worker that runs installed and
// does not announce self.update.component.v1 ("" for a fresh install).
func (c *AndroidCatalog) Target(installed string) AndroidTarget {
	return c.TargetFor(installed, false)
}

// TargetFor returns what to send to an Android Worker that runs installed
// ("" for a fresh ADB install: the newest compatible build). component is
// true for a Worker that announces self.update.component.v1: it can install
// a carried-only APK, verifying it with its component build. A fresh install
// can too (adb installs the bytes; their version code is the build's). It
// never blocks on the network.
func (c *AndroidCatalog) TargetFor(installed string, component bool) AndroidTarget {
	var inst version.SemVer
	fresh := installed == ""
	if !fresh {
		v, err := version.ParseVersion(installed)
		if err != nil {
			return AndroidTarget{Reason: "the Worker is a development build"}
		}
		inst = v
	}
	c.mu.RLock()
	listed, cands, st := c.listed, c.cands, c.status
	c.mu.RUnlock()
	if off := c.discoveryOff(); off || !listed || c.channelChanged(st.Channel) {
		if off {
			st.Off = true
		}
		return c.embedded(inst, fresh, st)
	}
	var blocked *AndroidCandidate
	for i := range cands {
		b, err := version.ParseVersion(cands[i].Build)
		if err != nil || (!fresh && b.Compare(inst) <= 0) {
			continue
		}
		if !cands[i].Compatible || (cands[i].Carried && !component && !fresh) {
			if blocked == nil {
				blocked = &cands[i]
			}
			continue
		}
		return AndroidTarget{Tag: cands[i].Tag, Build: cands[i].Build, Verified: true, Candidate: cands[i], Carried: cands[i].Carried}
	}
	if blocked != nil {
		why := blocked.Reason
		if blocked.Compatible {
			why = blocked.CarriedReason
		}
		return AndroidTarget{Reason: blocked.Build + " cannot be installed: " + why}
	}
	if st.Incomplete {
		return AndroidTarget{Reason: "not confirmed up to date: " + st.Reason}
	}
	if fresh {
		return AndroidTarget{Reason: "no verified Android release in the " + st.Channel + " channel"}
	}
	return AndroidTarget{Reason: "up to date: no newer verified Android release in the " + st.Channel + " channel"}
}

// discoveryOff reports whether update_check is off now (live, before the
// settings poll clears the catalog): no verified target is given then, so no
// automatic update is sent; an explicit Update keeps the image's own build.
// A setting that cannot be read counts as off.
func (c *AndroidCatalog) discoveryOff() bool {
	if c.Setting == nil {
		return false
	}
	v, err := c.Setting(config.KeyUpdateCheck)
	return err != nil || v != "on"
}

// channelChanged reports whether update_channel no longer matches the last
// answer (the next poll refreshes it).
func (c *AndroidCatalog) channelChanged(listed string) bool {
	if c.Setting == nil {
		return false
	}
	ch, err := c.Setting(config.KeyUpdateChannel)
	return err == nil && ch != listed
}

// embedded is the target without a catalog answer: the image's own Android
// build, for an explicit Update only.
func (c *AndroidCatalog) embedded(inst version.SemVer, fresh bool, st AndroidStatus) AndroidTarget {
	why := "the Hub has not listed the Android releases yet"
	switch {
	case st.Off:
		why = "release discovery is off (update_check off)"
	case st.Reason != "":
		why = "the Android release list is unavailable (" + st.Reason + ")"
	}
	hub, err := version.ParseVersion(c.Current)
	if err != nil || c.Embedded == nil {
		return AndroidTarget{Reason: why + "; this Hub is a development build"}
	}
	t, err := version.ParseVersion(c.Embedded())
	if err != nil {
		t = hub
	}
	if !fresh && t.Compare(inst) <= 0 {
		return AndroidTarget{Reason: why + "; the Worker already runs the Android build of this Hub (" + t.String() + ")"}
	}
	return AndroidTarget{Tag: t.String(), Build: t.String(),
		Reason: why + ": the Android build shipped with this Hub (" + t.String() + ") can be sent with Update"}
}

// Run refreshes after FirstDelay, then every Every (Wanted) or Idle, and when
// the settings change, until ctx ends.
func (c *AndroidCatalog) Run(ctx context.Context) {
	poll := c.Poll
	if poll <= 0 {
		poll = 15 * time.Second
	}
	t := time.NewTimer(c.FirstDelay)
	defer t.Stop()
	p := time.NewTicker(poll)
	defer p.Stop()
	c.schedule(c.FirstDelay)
	started, wanted := false, false
	every := c.Every
	if every <= 0 {
		every = time.Hour
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.C:
			if c.settingsChanged() {
				c.Refresh(ctx, true)
			}
			// The first Worker set to Automatic moves a daily schedule to
			// hourly at once (the cooldown still holds).
			if now := c.wanted(); started && now && !wanted {
				wanted = true
				c.Refresh(ctx, true)
				if !t.Stop() {
					select {
					case <-t.C:
					default:
					}
				}
				t.Reset(every)
				c.schedule(every)
			} else if !now {
				wanted = false
			}
			continue
		case <-t.C:
		}
		started = true
		c.Refresh(ctx, false)
		next := c.Idle
		if wanted = c.wanted(); wanted {
			next = every
		}
		if next <= 0 {
			next = time.Hour
		}
		t.Reset(next)
		c.schedule(next)
	}
}

func (c *AndroidCatalog) wanted() bool { return c.Wanted != nil && c.Wanted() }

func (c *AndroidCatalog) schedule(d time.Duration) {
	c.mu.Lock()
	c.status.NextAttempt = c.now().Add(d)
	c.mu.Unlock()
}

// settingsChanged reports whether the last answer was made with other
// settings: another channel, the check turned on, or turned off.
func (c *AndroidCatalog) settingsChanged() bool {
	check, err1 := c.Setting(config.KeyUpdateCheck)
	channel, err2 := c.Setting(config.KeyUpdateChannel)
	if err1 != nil || err2 != nil {
		return false
	}
	st := c.Status()
	if check != "on" {
		return !st.Off
	}
	return st.Off || st.Channel != channel
}

// Refresh lists the releases now and rebuilds the catalog. With cooldown it
// skips a listing less than MinRefresh after the previous one. It reports
// whether the release source was asked.
func (c *AndroidCatalog) Refresh(ctx context.Context, cooldown bool) bool {
	c.runMu.Lock()
	defer c.runMu.Unlock()
	check, err1 := c.Setting(config.KeyUpdateCheck)
	channel, err2 := c.Setting(config.KeyUpdateChannel)
	if err1 != nil || err2 != nil {
		c.log().Debug("Android release discovery skipped: the settings could not be read", "error", errors.Join(err1, err2))
		return false
	}
	if check != "on" {
		c.mu.Lock()
		c.cands, c.listed = nil, false
		c.status = AndroidStatus{Off: true, Channel: channel, NextAttempt: c.status.NextAttempt,
			Reason: "release discovery is off (update_check off); an administrator can still send an exact signed release"}
		c.mu.Unlock()
		return false
	}
	gap := c.MinRefresh
	if gap <= 0 {
		gap = time.Minute
	}
	if cooldown && !c.lastAt.IsZero() && c.now().Sub(c.lastAt) < gap {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	now := c.now()
	c.lastAt = now
	cands, pending, err := c.build(ctx, channel)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status.Off, c.status.LastAttempt = false, now
	if err != nil {
		if c.status.Channel != channel {
			c.cands, c.listed = nil, false
		}
		// The kept answer (if any) is not confirmed now: never "up to date".
		c.status.Channel, c.status.Reason, c.status.Incomplete = channel, err.Error(), true
		c.log().Debug("Android release discovery failed; keeping the last answer", "error", err)
		return true
	}
	c.cands, c.listed = cands, true
	c.status.Channel = channel
	if len(pending) > 0 {
		// Some releases are not verified yet: keep the found builds usable,
		// but do not report a confirmed, complete check.
		c.status.Incomplete = true
		c.status.Reason = "the signed metadata of " + strings.Join(pending, ", ") + " could not be checked yet; the next check tries again"
		return true
	}
	c.status.Incomplete, c.status.Reason, c.status.LastSuccess = false, "", now
	return true
}

// build lists the releases and turns the verified, in-channel APK releases
// into candidates, newest build first.
// pending names the releases left unverified this time (a passing
// failure, or beyond maxVerify).
func (c *AndroidCatalog) build(ctx context.Context, channel string) (cands []AndroidCandidate, pending []string, err error) {
	cur, curErr := version.ParseVersion(c.Current)
	sel, err := SelectorFor(channel, cur, curErr == nil)
	if err != nil {
		return nil, nil, err
	}
	rels, err := c.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	type entry struct {
		rel version.Release
		v   version.SemVer
	}
	var todo []entry
	seen := map[string]bool{}
	for _, r := range rels {
		if r.Draft || r.Prerelease || seen[r.Tag] {
			continue
		}
		v, _, err := version.ParseReleaseTag(r.Tag)
		if err != nil || v.IsPrerelease() {
			continue
		}
		if _, ok := r.Asset(version.APKAssetName(v)); !ok {
			continue
		}
		// A carried build is never newer than its release, so a release
		// older than the channel's floor cannot hold a build in it.
		if !inChannelFloor(sel, v) {
			continue
		}
		seen[r.Tag] = true
		todo = append(todo, entry{r, v})
	}
	sort.Slice(todo, func(i, j int) bool { return todo[i].v.Compare(todo[j].v) > 0 })
	c.mu.RLock()
	cache := make(map[string]verifiedMeta, len(c.verified))
	for k, v := range c.verified {
		cache[k] = v
	}
	c.mu.RUnlock()
	fresh := 0
	now := c.now()
	byBuild := map[string]AndroidCandidate{}
	carried := map[string]bool{}
	for _, e := range todo {
		_, apkOnly, _ := version.ParseReleaseTag(e.rel.Tag)
		key := assetKey(rels, e.rel, e.v, apkOnly)
		vm, ok := cache[e.rel.Tag]
		if !ok || vm.key != key || (vm.err != nil && now.Sub(vm.at) >= failedTTL) {
			if fresh >= maxVerify {
				pending = append(pending, e.rel.Tag)
				continue
			}
			fresh++
			m, err := c.Verify(ctx, rels, e.rel.Tag)
			if err != nil && ctx.Err() != nil {
				return nil, nil, err
			}
			vm = verifiedMeta{meta: m, err: err, key: key, at: now}
			if err != nil && version.Retryable(err) {
				// Passing: not remembered, tried again next time.
				delete(cache, e.rel.Tag)
				c.log().Debug("Android release skipped for now: its signed metadata could not be fetched", "tag", e.rel.Tag, "error", err)
				pending = append(pending, e.rel.Tag+" ("+err.Error()+")")
				continue
			}
			cache[e.rel.Tag] = vm
		}
		if vm.err != nil {
			c.log().Debug("Android release skipped: its signed metadata did not verify", "tag", e.rel.Tag, "error", vm.err)
			continue
		}
		m := vm.meta
		if !sel.Matches(m.Build) {
			continue
		}
		cand := AndroidCandidate{Tag: m.Tag, Build: m.Build.String(), VersionCode: m.VersionCode, Asset: m.Asset,
			SHA256: m.SHA256, Size: m.Size, APKOnly: m.APKOnly, ChecksumsSHA256: m.ChecksumsSHA256, InstallerSHA256: m.InstallerSHA256,
			Channel: channel, Compatible: true, CheckedAt: now}
		if _, err := version.NegotiateRanges(m.Range, c.HubRange); err != nil {
			cand.Compatible = false
			cand.Reason = fmt.Sprintf("%s speaks protocol %s and this Hub %s; update the Hub first", m.Tag, m.Range, c.HubRange)
		}
		prev, have := byBuild[cand.Build]
		switch {
		case m.Carried:
			// A renamed, carried APK keeps its old build: the original
			// release is sent instead, so that a Worker stages it with its
			// own version code. Alone it is not sent.
			if have {
				if !carried[cand.Build] && prev.SHA256 != cand.SHA256 {
					c.log().Warn("Android release: a carried APK differs from its original build", "tag", m.Tag, "build", cand.Build)
				}
				continue
			}
			cand.Carried = true
			cand.CarriedReason = fmt.Sprintf("the APK of build %s is published only inside %s (carried forward under a newer release number), "+
				"and this Minion app version cannot install it under that number; update the app by hand once, or publish the release %s", cand.Build, m.Tag, cand.Build)
			byBuild[cand.Build], carried[cand.Build] = cand, true
		case !have || carried[cand.Build] || prev.Tag != prev.Build && cand.Tag == cand.Build:
			// The original release; a full tag wins over an APK-only one of
			// the same version.
			if have && carried[cand.Build] && prev.SHA256 != cand.SHA256 {
				c.log().Warn("Android release: a carried APK differs from its original build", "tag", prev.Tag, "build", cand.Build)
			}
			byBuild[cand.Build], carried[cand.Build] = cand, false
		}
	}
	c.mu.Lock()
	c.verified = cache
	c.mu.Unlock()
	out := make([]AndroidCandidate, 0, len(byBuild))
	for _, cand := range byBuild {
		out = append(out, cand)
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := version.ParseVersion(out[i].Build)
		b, _ := version.ParseVersion(out[j].Build)
		return a.Compare(b) > 0
	})
	return out, pending, nil
}

// inChannelFloor reports whether a release of version v can hold a build in
// the channel: it is at or above the channel's first release.
func inChannelFloor(sel version.Selector, v version.SemVer) bool {
	switch sel.Kind {
	case version.SelectMinor:
		return v.Major > sel.Major || v.Major == sel.Major && v.Minor >= sel.Minor
	case version.SelectMajor:
		return v.Major >= sel.Major
	}
	return true
}
