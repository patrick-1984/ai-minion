package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/apikey"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/hub/web"
	"github.com/patrick-1984/ai-minion/internal/ratelimit"
)

// authCLIModuleOrder places the module of the CLI sign-in after the OIDC
// module (35), whose device sign-in and sign-in decision it uses, the REST
// module (40) and the API-key module (45), whose service makes the login
// keys; and before the web module (80), which serves the page.
const authCLIModuleOrder = 48

func init() { registerAuthCLIModule(DefaultRegistry) }

// registerAuthCLIModule registers the module of the CLI sign-in (epic E8,
// H36, W13) in r. It
//
//   - serves POST /api/v1/auth/cli/start and /poll (api.CLISignIns), whose
//     device sign-in is that of the OIDC providers with the sign-in decision
//     of the browser login, and whose login keys the API-key service makes;
//   - connects the page /login/cli/{id} (web.SetCLILoginPages).
func registerAuthCLIModule(r *Registry) {
	if err := r.Register("auth_cli", authCLIModuleOrder, initAuthCLI); err != nil {
		panic(err)
	}
}

func initAuthCLI(_ context.Context, env *Env) error {
	_, err := startAuthCLI(env)
	return err
}

// startAuthCLI connects the CLI sign-in to the Hub of env and returns it.
func startAuthCLI(env *Env) (*api.CLISignIns, error) {
	cfg, err := Require[*Config](env)
	if err != nil {
		return nil, err
	}
	signIn, err := Require[*oidc.Service](env)
	if err != nil {
		return nil, err
	}
	keys, err := Require[*apikey.Service](env)
	if err != nil {
		return nil, err
	}
	limiter, err := Require[*ratelimit.Limiter](env)
	if err != nil {
		return nil, err
	}
	nw, err := Require[*Network](env)
	if err != nil {
		return nil, err
	}
	mux, err := Require[*http.ServeMux](env)
	if err != nil {
		return nil, err
	}
	hub := cliSignInHub{oidc: signIn, keys: keys, log: cfg.logger()}
	svc, err := api.NewCLISignIns(api.CLISignInsConfig{
		Providers: hub.Providers, StartDevice: hub.StartDevice, Keys: hub,
		Limiter: limiter, ClientIP: nw.ClientIP, BaseURL: nw.BaseURL, Log: cfg.logger(),
	})
	if err != nil {
		return nil, err
	}
	svc.Register(mux)
	release := web.SetCLILoginPages(&web.CLILoginPages{Logins: svc})
	env.OnStop(func(context.Context) error {
		release()
		svc.Close()
		return nil
	})
	return svc, nil
}

// cliSignInHub is the Hub's side of the CLI sign-in: the identity providers
// and the device sign-in of the OIDC service, and the login keys of the
// API-key service.
type cliSignInHub struct {
	oidc *oidc.Service
	keys *apikey.Service
	log  *slog.Logger
}

// Providers returns the enabled, usable identity providers: those of the
// Hub's browser login. The registration domains play no part.
func (h cliSignInHub) Providers(ctx context.Context) ([]api.CLISignInProvider, error) {
	cfgs, err := h.oidc.Configs.OIDCProviders(ctx)
	if err != nil {
		return nil, err
	}
	var out []api.CLISignInProvider
	for _, c := range cfgs {
		if !c.Disabled && c.Validate() == nil {
			out = append(out, api.CLISignInProvider{ID: c.ID, Name: c.Name})
		}
	}
	return out, nil
}

// StartDevice starts the device sign-in of a command line at the provider.
// Its Await applies the sign-in decision of the browser login: the person's
// refusal at the provider and a refusal of the decision end the sign-in;
// device login that is not available leaves it for the Hub page.
func (h cliSignInHub) StartDevice(ctx context.Context, providerID string) (*api.CLIDeviceSignIn, error) {
	d, err := h.oidc.StartDeviceLogin(ctx, providerID)
	if err != nil {
		return nil, err
	}
	return &api.CLIDeviceSignIn{
		VerificationURI: d.VerificationURI, VerificationURIComplete: d.VerificationURIComplete, UserCode: d.UserCode, Expiry: d.Expiry,
		Await: func(ctx context.Context) (api.CLIUser, error) {
			u, refused, err := h.oidc.AwaitDeviceLogin(ctx, d)
			switch {
			case ctx.Err() != nil:
				return api.CLIUser{}, ctx.Err()
			case errors.Is(err, oidc.ErrDeviceRefused):
				return api.CLIUser{}, &api.CLISignInRefusedError{Reason: api.CLIRefusedAtProvider,
					Message: "The sign-in was refused at the identity provider."}
			case errors.Is(err, oidc.ErrDeviceUnavailable):
				return api.CLIUser{}, err
			case err != nil:
				h.log.Error("cli sign-in: the sign-in decision failed", "provider", providerID, "error", err.Error())
				return api.CLIUser{}, &api.CLISignInRefusedError{Reason: api.CLIRefusedFailed,
					Message: "The sign-in could not be completed. Nothing was changed."}
			case refused != nil:
				return api.CLIUser{}, &api.CLISignInRefusedError{Reason: refused.Reason, Message: refused.Message}
			}
			return deviceLoginUser(u)
		},
	}, nil
}

// deviceLoginUser is the account u that a device sign-in decided on, as the
// command line's sign-in takes it. An account that has to choose a new
// password first is refused, as the browser sends it to the password change
// before it can confirm anything: a login key would let it use the Hub
// without that change. A reset during the sign-in raises the credential
// version, which the issuance of the key compares.
func deviceLoginUser(u store.UserRow) (api.CLIUser, error) {
	if u.MustChangePassword {
		return api.CLIUser{}, &api.CLISignInRefusedError{Reason: api.CLIRefusedFailed,
			Message: "This account has to change its password first: sign in to the Hub in a browser, change the password, then run minion login again."}
	}
	return api.CLIUser{ID: u.ID, Username: u.Username, CredentialVersion: u.CredentialVersion}, nil
}

// CreateLoginKey implements api.LoginKeys with the API-key service.
func (h cliSignInHub) CreateLoginKey(ctx context.Context, u api.CLIUser, deviceLabel, auditDetail string) (string, string, error) {
	key, info, err := h.keys.CreateLoginKey(ctx, apikey.LoginKey{
		UserID: u.ID, CredentialVersion: u.CredentialVersion, DeviceLabel: deviceLabel, Detail: auditDetail,
	})
	if errors.Is(err, apikey.ErrLoginStale) {
		return "", "", &api.CLISignInRefusedError{Reason: api.CLIRefusedAccountChanged,
			Message: "The account was deactivated or its credentials changed during the sign-in. Sign in again."}
	}
	if err != nil {
		return "", "", err
	}
	return key, info.ID, nil
}

var _ api.LoginKeys = cliSignInHub{}
