package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/local"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/web"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

// registrationModuleOrder places the registration module after the workers
// and auth modules (30), whose connect handler, limiter and local login it
// uses, the OIDC module (35), whose device sign-in and page sign-in it
// connects, the API module (40), whose handler registry it extends, and the
// events module (55), whose bus carries registration_request; and before the
// web module (80).
const registrationModuleOrder = 58

// AuditActionRegistrationPolicySet is the audit action of
// oidc_registration_policy_set; the target is the provider id.
const AuditActionRegistrationPolicySet = "oidc.registration_policy_set"

func init() {
	// The settings of self-registration are read at each use.
	for _, key := range []string{config.KeyRegistrationPendingDays, config.KeyRegistrationMaxOpenPerIdentity,
		config.KeyRegistrationLocalAccounts} {
		DeclareLiveSetting(key)
	}
	registerRegistrationModule(DefaultRegistry, ops.Default)
}

// registerRegistrationModule registers the module of Worker self-registration
// (epic E2, flow 4.2) in r. It
//
//   - turns on the register mode of the Worker connect endpoint with the
//     registrations service (workers.Service.EnableRegistration), whose
//     sign-in port is the device sign-in of the OIDC providers through which
//     Workers may register (registrationSignIn);
//   - connects the sign-in on the Hub page (oidc.Service.SetRegistrationPage)
//     and the registration page and the menu "Registration requests"
//     (web.SetRegistrationPages), and publishes registration_request on the
//     event bus when the requests that wait for approval change;
//   - once the build switch of epic E3 is on (proto.PreRegisterEnabled),
//     connects the pre-registration: the page /register with the providers
//     through which Workers may register, and the sign-in with the purpose
//     preregister (oidc.Service.SetPreRegistration), whose answer shows the
//     code with the command that uses it;
//   - registers registration_request_list, registration_request_approve,
//     registration_request_reject, oidc_registration_policy_list and
//     oidc_registration_policy_set on the REST handler registry.
//
// A catalog without the registration operations (a test catalog) turns
// nothing on.
func registerRegistrationModule(r *Registry, catalog *ops.Registry) {
	err := r.Register("registration", registrationModuleOrder, func(ctx context.Context, env *Env) error {
		return initRegistration(ctx, env, catalog)
	}, DeclaresService[*workers.Registrations]())
	if err != nil {
		panic(err)
	}
}

func initRegistration(_ context.Context, env *Env, catalog *ops.Registry) error {
	if !catalogHas(catalog, ops.OpRegistrationRequestList, ops.OpRegistrationRequestApprove, ops.OpRegistrationRequestReject,
		ops.OpOIDCRegistrationPolicyList, ops.OpOIDCRegistrationPolicySet) {
		return nil
	}
	svc, err := Require[*workers.Service](env)
	if err != nil {
		return err
	}
	st, err := Require[*store.Store](env)
	if err != nil {
		return err
	}
	settings, err := Require[*SettingsService](env)
	if err != nil {
		return err
	}
	signIn, err := Require[*oidc.Service](env)
	if err != nil {
		return err
	}
	nw, err := Require[*Network](env)
	if err != nil {
		return err
	}
	handlers, err := Require[*api.Registry](env)
	if err != nil {
		return err
	}
	az, err := Require[*authz.Authorizer](env)
	if err != nil {
		return err
	}
	limiter, err := Require[*ratelimit.Limiter](env)
	if err != nil {
		return err
	}
	passwords, err := Require[*local.Authenticator](env)
	if err != nil {
		return err
	}
	bus, err := Require[*workers.EventHub](env)
	if err != nil {
		return err
	}

	resolver := settings.Resolver()
	// A value that registration would refuse is refused when it is saved.
	for key, parse := range map[string]func(string) (int, error){
		config.KeyRegistrationPendingDays:        config.ParseRegistrationPendingDays,
		config.KeyRegistrationMaxOpenPerIdentity: config.ParseRegistrationMaxOpenPerIdentity,
	} {
		settings.OnChange([]string{key}, func(proposed *config.Resolver) error {
			res, err := proposed.Resolve(key)
			if err != nil {
				return err
			}
			if _, err := parse(res.Value); err != nil {
				return fmt.Errorf("%s must be a whole number from 1", key)
			}
			return nil
		}, nil)
	}
	pol := &registrationPolicy{oidc: signIn, store: st,
		settings: func() (config.HubRegistration, error) { return config.ResolveHubRegistration(resolver) }}
	regs, err := svc.EnableRegistration(workers.RegistrationOptions{
		SignIn: registrationSignIn{pol: pol},
		Settings: func(context.Context) (config.HubRegistration, error) {
			return config.ResolveHubRegistration(resolver)
		},
		BaseURL: nw.BaseURL,
		Changed: bus.PublishRegistrationRequest,
	})
	if err != nil {
		return fmt.Errorf("registration: %w", err)
	}
	signIn.SetRegistrationPage(registrationPage{regs: regs, pol: pol})
	pages := &web.RegistrationPages{
		Requests: regs, Passwords: passwords, Limiter: limiter, ClientIP: nw.ClientIP, EffectiveHTTPS: nw.EffectiveHTTPS,
	}
	if proto.PreRegisterEnabled {
		pages.PreRegisterProviders = func(ctx context.Context) ([]proto.RegisterProvider, error) {
			p, err := registrationSignIn{pol: pol}.Providers(ctx)
			return p.Registering, err
		}
		signIn.SetPreRegistration(registrationPage{regs: regs, pol: pol})
	}
	release := web.SetRegistrationPages(pages)
	env.OnStop(func(context.Context) error {
		release()
		signIn.SetRegistrationPage(nil)
		signIn.SetPreRegistration(nil)
		return nil
	})
	if err := api.RegisterRegistrationRequestHandlers(handlers, regs, az); err != nil {
		return fmt.Errorf("registration: %w", err)
	}
	if err := registerRegistrationPolicyOps(handlers, pol); err != nil {
		return fmt.Errorf("registration: %w", err)
	}
	return Provide(env, regs)
}

// registrationPolicy is the list of e-mail domains that may register Workers
// through each provider: the list of MINION_OIDC_REGISTRATION_DOMAINS for the
// provider of the settings when it is set, the stored list otherwise.
type registrationPolicy struct {
	oidc     *oidc.Service
	store    *store.Store
	settings func() (config.HubRegistration, error)
}

// providers returns the configured providers, enabled or not.
func (p *registrationPolicy) providers(ctx context.Context) ([]oidc.Config, error) {
	return p.oidc.Configs.OIDCProviders(ctx)
}

// domains returns the domains of the provider; none means that no Worker
// registers through it.
func (p *registrationPolicy) domains(ctx context.Context, providerID string) ([]string, error) {
	if providerID == oidc.DefaultProviderID {
		h, err := p.settings()
		if err != nil {
			return nil, err
		}
		if h.DefaultProviderDomainsSet {
			return h.DefaultProviderDomains, nil
		}
	}
	return p.store.RegistrationDomains(ctx, providerID)
}

// signInDomains returns the domains of the provider for a sign-in that is
// about to be filed, whose identity the provider configuration used verified:
// none when that provider is no longer configured and enabled with the same
// issuer, client and TLS trust settings, so that a sign-in that was started
// before an administrator turned the provider off or changed it cannot
// register a Worker.
func (p *registrationPolicy) signInDomains(ctx context.Context, used oidc.Config) ([]string, error) {
	cfgs, err := p.providers(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range cfgs {
		if !c.Disabled && c.Validate() == nil && c.SameVerification(used) {
			return p.domains(ctx, c.ID)
		}
	}
	return nil, nil
}

// recheck is the check of a sign-in by the provider configuration used, with
// the e-mail address email, while its request is filed: the provider is
// still the one that verified it and the domain of email is still allowed.
func (p *registrationPolicy) recheck(used oidc.Config, email string) func(context.Context) error {
	return func(ctx context.Context) error {
		domains, err := p.signInDomains(ctx, used)
		if err != nil {
			return err
		}
		// The address was verified at the sign-in; only its domain is checked
		// against the list as it is now.
		if _, _, reason := oidc.CheckRegistrationEmail(map[string]any{"email": email, "email_verified": true}, domains); reason != oidc.RegistrationAllowed {
			return &workers.SignInRefusedError{Reason: proto.SignInRefusedDomain}
		}
		return nil
	}
}

// registrationSignIn is the sign-in port of the registrations service: the
// device sign-in of the Hub at the providers through which Workers may
// register, with the check of the e-mail address against their domains.
type registrationSignIn struct {
	pol *registrationPolicy
}

// Providers implements workers.RegistrationSignIn: the enabled providers
// that have at least one registration domain.
func (s registrationSignIn) Providers(ctx context.Context) (workers.SignInProviders, error) {
	cfgs, err := s.pol.providers(ctx)
	if err != nil {
		return workers.SignInProviders{}, err
	}
	var out workers.SignInProviders
	for _, c := range cfgs {
		if c.Disabled || c.Validate() != nil {
			continue
		}
		out.OIDC = true
		domains, err := s.pol.domains(ctx, c.ID)
		if err != nil {
			return workers.SignInProviders{}, err
		}
		if len(domains) > 0 {
			out.Registering = append(out.Registering, proto.RegisterProvider{ID: c.ID, Name: c.Name})
		}
	}
	return out, nil
}

// StartDevice implements workers.RegistrationSignIn with the device sign-in
// of the provider. Await maps the person's refusal at the provider and an
// e-mail address that may not register to a refusal; every other failure
// leaves the device sign-in, and the Hub page is used.
func (s registrationSignIn) StartDevice(ctx context.Context, providerID string) (*workers.DeviceSignIn, error) {
	d, err := s.pol.oidc.StartDeviceSignIn(ctx, providerID)
	if err != nil {
		return nil, err
	}
	return &workers.DeviceSignIn{
		VerificationURI: d.VerificationURI, VerificationURIComplete: d.VerificationURIComplete, UserCode: d.UserCode, Expiry: d.Expiry,
		Await: func(ctx context.Context) (workers.SignInIdentity, error) {
			ident, err := s.pol.oidc.AwaitDeviceSignIn(ctx, d)
			switch {
			case ctx.Err() != nil:
				return workers.SignInIdentity{}, ctx.Err()
			case errors.Is(err, oidc.ErrDeviceRefused):
				return workers.SignInIdentity{}, &workers.SignInRefusedError{Reason: proto.SignInRefusedAtProvider}
			case err != nil:
				return workers.SignInIdentity{}, err
			}
			domains, err := s.pol.signInDomains(ctx, d.Config())
			if err != nil {
				return workers.SignInIdentity{}, err
			}
			email, _, reason := oidc.CheckRegistrationEmail(ident.Claims, domains)
			switch reason {
			case oidc.RegistrationEmailUnverified:
				return workers.SignInIdentity{}, &workers.SignInRefusedError{Reason: proto.SignInRefusedEmailUnverified}
			case oidc.RegistrationDomainNotAllowed:
				return workers.SignInIdentity{}, &workers.SignInRefusedError{Reason: proto.SignInRefusedDomain}
			}
			return workers.SignInIdentity{ProviderID: providerID, Issuer: ident.Issuer, Subject: ident.Subject, Email: email,
				Recheck: s.pol.recheck(d.Config(), email)}, nil
		},
	}, nil
}

// registrationPage is the registrations service as the sign-in on the Hub
// page uses it (oidc.RegistrationPage).
type registrationPage struct {
	regs *workers.Registrations
	pol  *registrationPolicy
}

func (p registrationPage) PageSignIn(requestID string) (string, bool, bool) {
	return p.regs.PageSignIn(requestID)
}

func (p registrationPage) PageProviders(requestID string) []proto.RegisterProvider {
	return p.regs.PageProviders(requestID)
}

func (p registrationPage) RegistrationDomains(ctx context.Context, cfg oidc.Config) ([]string, error) {
	return p.pol.signInDomains(ctx, cfg)
}

func (p registrationPage) RegistrationSignedIn(ctx context.Context, requestID string, who oidc.RegistrationIdentity) error {
	return p.regs.SignedIn(ctx, requestID, workers.SignInIdentity{
		ProviderID: who.ProviderID, Issuer: who.Issuer, Subject: who.Subject, Email: who.Email,
		Recheck: p.pol.recheck(who.Config, who.Email),
	})
}

func (p registrationPage) RegistrationRefused(ctx context.Context, requestID, reason string) error {
	return p.regs.SignInRefused(ctx, requestID, reason)
}

// PreRegister implements oidc.PreRegistration: the pre-registration of the
// registrations service, and the command with its code for the Hub at hubURL.
func (p registrationPage) PreRegister(ctx context.Context, who oidc.RegistrationIdentity, name, hubURL string) (oidc.PreRegistered, error) {
	res, err := p.regs.PreRegister(ctx, workers.SignInIdentity{
		ProviderID: who.ProviderID, Issuer: who.Issuer, Subject: who.Subject, Email: who.Email,
	}, name)
	if err != nil {
		return oidc.PreRegistered{}, err
	}
	return oidc.PreRegistered{Code: res.Code.String(), Command: api.WorkerUpCommand(hubURL, res.Code), ExpiresAt: res.ExpiresAt}, nil
}

var (
	_ oidc.RegistrationPage = registrationPage{}
	_ oidc.PreRegistration  = registrationPage{}
)

// registerRegistrationPolicyOps binds oidc_registration_policy_list and
// oidc_registration_policy_set, with the Hub-wide scope rule of the other
// OIDC operations. The list has an entry for every configured provider, with
// its domains and whether it announces device login. The list of the
// provider of the settings is refused while MINION_OIDC_REGISTRATION_DOMAINS
// sets it. A change writes its audit row in its transaction.
func registerRegistrationPolicyOps(r *api.Registry, pol *registrationPolicy) error {
	if err := api.HandleTyped(r, ops.OpOIDCRegistrationPolicyList, func(ctx context.Context, c *api.Call, _ ops.OIDCRegistrationPolicyListArgs) (ops.OIDCRegistrationPolicyListResult, error) {
		if err := requireHubWideScope(c.Principal); err != nil {
			return ops.OIDCRegistrationPolicyListResult{}, err
		}
		cfgs, err := pol.providers(ctx)
		if err != nil {
			return ops.OIDCRegistrationPolicyListResult{}, err
		}
		var res ops.OIDCRegistrationPolicyListResult
		for _, cfg := range cfgs {
			domains, err := pol.domains(ctx, cfg.ID)
			if err != nil {
				return ops.OIDCRegistrationPolicyListResult{}, err
			}
			res.Policies = append(res.Policies, ops.OIDCRegistrationPolicyInfo{
				ProviderID: cfg.ID, Domains: domains, DeviceLogin: pol.oidc.AnnouncesDeviceLogin(ctx, cfg.ID),
			})
		}
		return res, nil
	}); err != nil {
		return err
	}
	return api.HandleTyped(r, ops.OpOIDCRegistrationPolicySet, func(ctx context.Context, c *api.Call, a ops.OIDCRegistrationPolicySetArgs) (ops.WriteResult, error) {
		if err := requireHubWideScope(c.Principal); err != nil {
			return ops.WriteResult{}, err
		}
		cfgs, err := pol.providers(ctx)
		if err != nil {
			return ops.WriteResult{}, err
		}
		known := false
		for _, cfg := range cfgs {
			known = known || cfg.ID == a.ProviderID
		}
		if !known {
			return ops.WriteResult{}, proto.NewError(proto.CodeNotFound, "no such OIDC provider")
		}
		if a.ProviderID == oidc.DefaultProviderID {
			h, err := pol.settings()
			if err != nil {
				return ops.WriteResult{}, err
			}
			if h.DefaultProviderDomainsSet {
				return ops.WriteResult{}, proto.NewError(proto.CodeConflict, "the registration domains of this provider are set by "+
					config.EnvOIDCRegistrationDomains)
			}
		}
		now := store.UnixMS(time.Now())
		err = pol.store.PutRegistrationDomains(ctx, store.PutRegistrationDomainsParams{
			ProviderID: a.ProviderID, Domains: a.Domains,
			Audit: &store.AuditRow{ID: store.NewID(), TS: now, Actor: c.Identity.Actor, ActingAs: c.Identity.ActingAs,
				Action: AuditActionRegistrationPolicySet, Target: a.ProviderID, Outcome: api.AuditOutcomeOK},
		})
		if err != nil {
			return ops.WriteResult{}, err
		}
		return ops.WriteResult{Outcome: ops.OutcomeDelivered}, nil
	})
}
