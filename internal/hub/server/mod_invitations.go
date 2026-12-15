package server

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/audit"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/local"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/hubid"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/web"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

// invitationsModuleOrder places the invitations module after the workers
// module (30), whose identity and connect handler it needs, the auth module
// (30), whose shared limiter and password check it uses, the OIDC module
// (35), whose re-authentication shows an invitation code, and the API module
// (40), whose handler registry it extends.
const invitationsModuleOrder = 45

func init() { registerInvitationsModule(DefaultRegistry) }

// registerInvitationsModule registers the invitations module in r (Story
// 4.5). It
//
//   - resolves the infrastructure enrollment settings
//     (MINION_INFRA_INVITE_KEY_FILE, infra_default_owner) and loads the
//     Hub-wide infrastructure key, if one is configured;
//   - builds the invitation service and registers the operations of the
//     invitation codes (invitation_create, invitation_list,
//     invitation_revoke, invitation_reveal and worker_enrollment_reissue) on
//     the REST handler registry, and provides the service, whose key part
//     makes one-time keys only, to the web pages;
//   - builds the enroller (shared limiter, audit log, infrastructure key) and
//     registers it as the handler of the enroll_invite and enroll_code modes
//     of the Worker connect endpoint.
func registerInvitationsModule(r *Registry) {
	err := r.Register("invitations", invitationsModuleOrder, initInvitations,
		DeclaresService[*workers.Invitations](),
		DeclaresService[*workers.Enroller](),
	)
	if err != nil {
		panic(err)
	}
}

func initInvitations(_ context.Context, env *Env) error {
	cfg, err := Require[*Config](env)
	if err != nil {
		return err
	}
	st, err := Require[*store.Store](env)
	if err != nil {
		return err
	}
	az, err := Require[*authz.Authorizer](env)
	if err != nil {
		return err
	}
	alog, err := Require[*audit.Log](env)
	if err != nil {
		return err
	}
	settings, err := Require[*SettingsService](env)
	if err != nil {
		return err
	}
	limiter, err := Require[*ratelimit.Limiter](env)
	if err != nil {
		return err
	}
	svc, err := Require[*workers.Service](env)
	if err != nil {
		return err
	}
	handlers, err := Require[*api.Registry](env)
	if err != nil {
		return err
	}

	infra, err := config.ResolveHubInfra(settings.Resolver())
	if err != nil {
		return fmt.Errorf("invitations settings: %w", err)
	}
	fpr := svc.Identity().Fingerprint // the ROOT fingerprint, read at each use
	var infraKey *workers.InfraKey
	if infra.InviteKeyFile != "" {
		// An unreadable or malformed key file stops the start: a Hub that
		// silently ignored it would reject every infrastructure Worker.
		if fpr() == "" {
			return fmt.Errorf("invitations: MINION_INFRA_INVITE_KEY_FILE names a key bound to the Hub identity, but the Hub has no root key yet: remove (unset) MINION_INFRA_INVITE_KEY_FILE, start the Hub, set the Hub passphrase, then set MINION_INFRA_INVITE_KEY_FILE again and restart")
		}
		if infraKey, err = workers.LoadInfraKey(infra.InviteKeyFile, fpr()); err != nil {
			return fmt.Errorf("invitations: %w", err)
		}
	}

	idsvc, err := HubIdentity(env)
	if err != nil {
		return err
	}
	inv, err := workers.NewInvitations(workers.InvitationsConfig{
		Store: st, RootFunc: invitationRoot(idsvc), Auditor: alog, Online: svc.Registry(), Logger: cfg.logger(),
	})
	if err != nil {
		return fmt.Errorf("invitations: %w", err)
	}
	// No operation makes a key: the key service, provided below, stays for
	// the web pages, and the Hub page makes one-time keys for small devices
	// with it (Q1).
	if err := registerInvitationCodes(env, handlers, inv, az, st); err != nil {
		return fmt.Errorf("invitations: %w", err)
	}
	enr, err := workers.NewEnroller(workers.EnrollConfig{
		Store: st, FingerprintFunc: fpr, Limiter: limiter, Auditor: alog,
		Infra: infraKey, InfraOwner: infra.DefaultOwner, InfraExpiry: infraExpiry(infra), Logger: cfg.logger(),
	})
	if err != nil {
		return fmt.Errorf("invitations: %w", err)
	}
	if err := workers.RegisterEnroller(svc.Handler(), enr); err != nil {
		return fmt.Errorf("invitations: register the enroll_invite handler: %w", err)
	}
	if err := workers.RegisterCodeEnroller(svc.Handler(), enr); err != nil {
		return fmt.Errorf("invitations: register the enroll_code handler: %w", err)
	}
	if err := Provide(env, inv); err != nil {
		return err
	}
	if err := Provide(env, enr); err != nil {
		return err
	}
	// The sealed value of a code that can no longer be redeemed (revoked,
	// retired, expired, or used up for a day) is erased at start and then
	// every codeEraseEvery (plan 4.1).
	run, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	started := false
	env.OnStart(func(context.Context) error {
		started = true
		go func() { defer close(done); eraseSpentCodes(run, inv, codeEraseEvery, cfg.logger()) }()
		return nil
	})
	env.OnStop(func(stop context.Context) error {
		cancel()
		if !started {
			return nil
		}
		select {
		case <-done:
		case <-stop.Done():
		}
		return nil
	})
	return nil
}

// codeEraseEvery is the interval of the erasure of spent invitation codes.
// A used-up code is erased codeEraseEvery early, so that none keeps its
// sealed value longer than store.CodeCommitLife (24 hours) after its last
// use; a short interval keeps nearly all of that day for a retry.
const codeEraseEvery = 5 * time.Minute

// eraseSpentCodes erases the sealed values of spent invitation codes now and
// then every interval until ctx ends. A failure is logged; the next run
// tries again.
func eraseSpentCodes(ctx context.Context, inv *workers.Invitations, every time.Duration, log *slog.Logger) {
	erase := func() {
		if _, err := inv.EraseSpentCodes(ctx, every); err != nil && ctx.Err() == nil {
			log.Warn("invitations: the sealed values of spent invitation codes could not be erased; the next run tries again", "error", err.Error())
		}
	}
	erase()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			erase()
		}
	}
}

// infraExpiry maps infra_invite_key_days to the lifetime the enroller gives a
// new key file row: 0 days means no expiry.
func infraExpiry(infra config.HubInfra) time.Duration {
	if infra.InviteKeyLifetime <= 0 {
		return workers.NoInfraExpiry
	}
	return infra.InviteKeyLifetime
}

// invitationRoot is the root a new invitation key names: the root of the
// serving snapshot (hubid.Service.InvitationRoot). While a recorded root
// differs from it (a rotation that is not confirmed durable) the creation is
// refused with conflict; the insert then compares the stored root with this
// serving root in its own transaction (InsertInvitationForRoot).
func invitationRoot(svc *hubid.Service) func(ctx context.Context) (identity.Fingerprint, error) {
	return func(ctx context.Context) (identity.Fingerprint, error) {
		fp, err := svc.InvitationRoot(ctx)
		if err != nil {
			var he *hubid.Error
			if errors.As(err, &he) && he.Code == hubid.CodeConflict {
				return "", proto.NewError(proto.CodeConflict, he.Msg)
			}
			return "", err
		}
		return identity.Fingerprint(fp), nil
	}
}

// registerInvitationCodes registers the operations of the invitation codes
// (epic E1) and lets the OIDC re-authentication show the code of one
// invitation (invitation_reveal, H24).
func registerInvitationCodes(env *Env, handlers *api.Registry, inv *workers.Invitations, az *authz.Authorizer, st *store.Store) error {
	nw, err := Require[*Network](env)
	if err != nil {
		return err
	}
	passwords, err := Require[*local.Authenticator](env)
	if err != nil {
		return err
	}
	oidcSvc, err := Require[*oidc.Service](env)
	if err != nil {
		return err
	}
	err = api.RegisterInvitationCodeHandlers(handlers, api.InvitationCodeConfig{
		Service: inv, Decider: az, HubURL: nw.BaseURL, Passwords: passwords,
	})
	if err != nil {
		return fmt.Errorf("register the API handlers: %w", err)
	}
	oidcSvc.SetInvitationRevealer(invitationRevealer{inv: inv, users: st})
	// The answer page of a reveal shows the code's QR code and the panel that
	// waits for its devices, as the Hub's own pages do (v0.35.0), with the
	// warning of a code that approves at once from the start. Without the
	// approval mode it shows no QR code.
	rv := invitationRevealer{inv: inv, users: st}
	oidcSvc.SetRevealPanel(func(r *http.Request, userID, invitationID, code string) template.HTML {
		atOnce, ok := rv.approvesAtOnce(r.Context(), userID, invitationID)
		if !ok {
			return ""
		}
		return web.RevealPanel(r, invitationID, code, atOnce)
	})
	return nil
}

// approvesAtOnce reports whether the invitation invitationID approves its
// Worker at once, read as userID (the creator, or an active admin, as for the
// reveal); ok is false when it cannot be read.
func (r invitationRevealer) approvesAtOnce(ctx context.Context, userID, invitationID string) (atOnce, ok bool) {
	u, err := r.users.UserByID(ctx, userID)
	if err != nil || !u.Active {
		return false, false
	}
	admin := u.Role == string(authz.RoleAdmin)
	codes, err := r.inv.ListCodes(ctx, workers.InvitationCaller{UserID: userID, Actor: userID, Admin: admin}, admin)
	if err != nil {
		return false, false
	}
	for _, c := range codes {
		if c.ID == invitationID {
			return c.ApproveAtOnce, true
		}
	}
	return false, false
}

// invitationRevealer shows the code of an invitation at the end of an OIDC
// re-authentication made for it. The user is the one the re-authentication
// proved; an inactive user is refused, and an active admin may see every
// invitation, as in the operation.
type invitationRevealer struct {
	inv   *workers.Invitations
	users interface {
		UserByID(ctx context.Context, id string) (store.UserRow, error)
	}
}

func (r invitationRevealer) RevealInvitationCode(ctx context.Context, userID, sessionID, invitationID string) (string, error) {
	u, err := r.users.UserByID(ctx, userID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "", proto.NewError(proto.CodeForbidden, "unknown account")
	case err != nil:
		return "", err
	case !u.Active:
		return "", proto.NewError(proto.CodeForbidden, "the account is deactivated")
	}
	caller := workers.InvitationCaller{UserID: userID, Actor: userID, Admin: u.Role == string(authz.RoleAdmin), SessionID: sessionID}
	code, err := r.inv.RevealCode(ctx, caller, invitationID)
	if err != nil {
		return "", err
	}
	return code.String(), nil
}
