package apikey

import (
	"context"
	"errors"
	"fmt"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

// ErrLoginStale is returned by [Service.CreateLoginKey] when the account
// changed after its sign-in was decided: it was deactivated, or its
// credentials changed (a password reset or change, the loss of every role).
// No key was made; the person signs in again.
var ErrLoginStale = errors.New("apikey: the account changed after the sign-in")

// loginActions are the actions of a login key: every action, so that the key
// may do what its owner may do. authz intersects them with the owner's
// current permissions on every decision (AD-11).
var loginActions = []ops.Action{
	ops.ActionAppInstall, ops.ActionFileRead, ops.ActionFileWrite, ops.ActionManage,
	ops.ActionMessage, ops.ActionOperate, ops.ActionRead,
}

// LoginKey describes the login key of a command line that a person signed in
// with `minion login` (epic E8, H36).
type LoginKey struct {
	// UserID is the Hub user the sign-in decided on.
	UserID string
	// CredentialVersion is the credential_version of the account when the
	// sign-in was decided; the key is refused when it changed since.
	CredentialVersion int64
	// DeviceLabel is the label of the command line's device. It is also the
	// key's name.
	DeviceLabel string
	// Detail is the audit detail of the creation (k=v pairs, no names).
	Detail string
}

// CreateLoginKey makes the login key of a command line: an API key of the
// user with the origin login and the device label, the user's own rights (the
// scope everything with every action, which authz intersects with what the
// user holds) and no expiry (Q10). The Hub makes it for the sign-in; no person
// chooses its scope or sees it. It returns the key text, which only the
// command line receives, and the stored description. The key and its audit
// row are written in one transaction, and only while the account is active
// with the credential version of its sign-in ([ErrLoginStale] otherwise).
//
// Every sign-in makes its own key, also for a device label that already has
// one: a sign-in never ends another one (Q10).
func (s *Service) CreateLoginKey(ctx context.Context, k LoginKey) (string, ops.APIKeyInfo, error) {
	if k.UserID == "" || k.CredentialVersion <= 0 || k.DeviceLabel == "" {
		return "", ops.APIKeyInfo{}, errors.New("apikey: a login key needs a user, its credential version and a device label")
	}
	key := identity.NewAPIKey()
	hash := key.Hash()
	row := store.APIKeyRow{
		ID: store.NewID(), OwnerID: k.UserID, Name: k.DeviceLabel,
		Hash: hash[:], Hint: key.Hint(),
		Actions:                 actionStrings(canonicalActions(loginActions)),
		CreatedAt:               store.UnixMS(s.now()),
		Scopes:                  []store.APIKeyScopeRow{{Kind: ops.KeyResourceEverything}},
		Origin:                  store.APIKeyOriginLogin,
		DeviceLabel:             k.DeviceLabel,
		IssuerCredentialVersion: k.CredentialVersion,
	}
	audit := &store.AuditRow{
		ID: store.NewID(), TS: row.CreatedAt, Actor: k.UserID, Action: AuditActionCreate, Target: row.ID,
		Outcome: auditSuccess, Detail: k.Detail,
	}
	if err := s.repo.CreateAPIKey(ctx, row, audit); err != nil {
		if errors.Is(err, store.ErrStaleIssuer) {
			return "", ops.APIKeyInfo{}, ErrLoginStale
		}
		return "", ops.APIKeyInfo{}, fmt.Errorf("apikey: create the login key: %w", err)
	}
	return key.String(), info(row), nil
}
