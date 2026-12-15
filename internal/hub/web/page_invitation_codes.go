package web

// The pages of the invitation codes (epic E1, items W1 and W2):
//
//   - the Add worker page offers "Invite with a code": a name, the validity
//     (1 hour preselected; unlimited and a typed validity for an admin), the
//     number of machines and, for an admin, the kind and "Approve the Worker
//     at once". The post is one invitation_create call as the signed-in user;
//     its answer shows the code, the one line with the code and the hosted
//     installer commands with the code, once. Below it, the form "One-time
//     key for a small device" makes a one-time invitation key for an ESP32 or
//     an OpenWrt device, which cannot use codes; its answer shows the key,
//     once, and no command;
//   - the Invitations page lists the codes by their pairing id, never the
//     code itself, with revoke and, for an unused code, "Show code", which
//     asks for the credential again every time: the password of a local
//     session goes with the invitation_reveal call; a session that signed in
//     through an identity provider is sent through the provider again, whose
//     answer page shows the code. A second table lists the invitation keys
//     with revoke.
//
// No operation makes, lists or revokes an invitation key, so the one-time
// keys go through the key service itself ([SetOneTimeKeys]), as the signed-in
// user; the service decides what that user may do and audits it.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/patrick-1984/ai-minion/internal/hub/api"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/oidc"
	"github.com/patrick-1984/ai-minion/internal/hub/auth/session"
	"github.com/patrick-1984/ai-minion/internal/hub/workers"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Posts of the code pages.
const (
	pathAddWorkerCode = pathAddWorker + "/code"
	pathAddWorkerKey  = pathAddWorker + "/key"
)

// OneTimeKeys is the key service the pages use for the one-time keys of small
// devices; *workers.Invitations implements it. It decides with the caller what
// may be made, listed and revoked, and audits it.
type OneTimeKeys interface {
	Create(ctx context.Context, caller workers.InvitationCaller, a ops.InvitationCreateArgs) (ops.InvitationCreateResult, error)
	List(ctx context.Context, caller workers.InvitationCaller, all bool) (ops.InvitationListResult, error)
	Revoke(ctx context.Context, caller workers.InvitationCaller, id string) error
}

var _ OneTimeKeys = (*workers.Invitations)(nil)

type oneTimeKeysBox struct{ k OneTimeKeys }

var oneTimeKeys atomic.Pointer[oneTimeKeysBox]

// SetOneTimeKeys connects the pages to the key service (the Hub's web module
// passes the invitation service). nil disconnects them. The returned function
// disconnects k again, but only while it is still the connected service (as
// for [SetPublicURL]).
func SetOneTimeKeys(k OneTimeKeys) (release func()) {
	if k == nil {
		oneTimeKeys.Store(nil)
		return func() {}
	}
	b := &oneTimeKeysBox{k: k}
	oneTimeKeys.Store(b)
	return func() { oneTimeKeys.CompareAndSwap(b, nil) }
}

// keyCaller is the signed-in user as the key service sees them: the user the
// pages act for, the session's user as the actor, and admin only for an
// admin acting as themselves.
func keyCaller(r *http.Request) (workers.InvitationCaller, bool) {
	sess, ok := session.FromContext(r.Context())
	if !ok {
		return workers.InvitationCaller{}, false
	}
	u, _ := userOf(r)
	c := workers.InvitationCaller{UserID: u.ID, Actor: sess.UserID, Admin: u.Admin}
	if sess.ActAs != nil {
		c.ActingAs = sess.ActAs.TargetID
	}
	return c, true
}

// serviceErrorText is the sentence shown for a failure of the key service.
func serviceErrorText(err error) string {
	var pe *proto.Error
	if errors.As(err, &pe) && pe.Message != "" {
		return pe.Message
	}
	return "The Hub could not complete the request."
}

// codeValidities are the validities a code can be given from the list; an
// admin may also choose unlimited or type one.
var codeValidities = []Choice{
	{Value: "1h", Label: "1 hour"}, {Value: "4h", Label: "4 hours"}, {Value: "8h", Label: "8 hours"},
	{Value: "1d", Label: "1 day"}, {Value: "1w", Label: "1 week"},
}

// codeValidityChoices lists the validities of the code form, 1 hour
// preselected; unlimited only for an admin.
func codeValidityChoices(admin bool) []Choice {
	out := append([]Choice(nil), codeValidities...)
	if admin {
		out = append(out, Choice{Value: ops.InvitationValidityUnlimited, Label: "Unlimited"})
	}
	for i := range out {
		out[i].Selected = out[i].Value == ops.InvitationValidityDefault
	}
	return out
}

// keyTTLChoices lists the validity choices of the one-time key of a small
// device: those of the invitation keys, with 1 hour preselected.
func keyTTLChoices(admin bool) []Choice {
	out := invitationTTLChoices(admin)
	for i := range out {
		out[i].Selected = out[i].Value == ops.TTL1h
	}
	return out
}

// maxCodeUses is the most machines one code may admit for this person.
func maxCodeUses(admin bool) int {
	if admin {
		return ops.MaxInvitationUses
	}
	return ops.MaxReusableUsesNonAdmin
}

// usableHubURL returns the address Workers use to reach this Hub, or "" when
// the Hub does not know one that a Worker can use.
func usableHubURL(r *http.Request) string {
	server := hubURL(r)
	if server == placeholderHub || identity.ValidateJoinHubURL(server) != nil {
		return ""
	}
	return server
}

const noHubAddressText = "The Hub does not know the address Workers use to reach it, so nothing was created. " +
	"Set MINION_PUBLIC_URL on the Hub (for example https://hub.example.com:8443) and try again."

// codeCreated is what the code_created fragment renders: the code, once,
// with its QR code and the wait panel (nil QR: no QR code, see newInviteQR).
type codeCreated struct {
	Name, Code, Command, Expires, Kind string
	MaxUses                            int
	ApproveAtOnce                      bool
	UsageDisclosure                    string
	Hosted                             hostedCode
	QR                                 *InviteQR
}

func handleAddWorkerCode(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name != "" && !ops.ValidWorkerName(name) {
		writeResultError(w, "The name can have at most "+strconv.Itoa(ops.MaxWorkerNameLen)+" characters, without spaces or colons.")
		return
	}
	validity := r.PostFormValue("validity")
	if v := strings.TrimSpace(r.PostFormValue("validity_other")); v != "" {
		validity = v
	}
	uses := 1
	if v := strings.TrimSpace(r.PostFormValue("max_uses")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeResultError(w, "The number of machines must be a whole number from 1.")
			return
		}
		uses = n
	}
	server := usableHubURL(r)
	if server == "" {
		writeResultError(w, noHubAddressText)
		return
	}
	args := ops.InvitationCodeCreateArgs{Label: name, WorkerName: name, Validity: validity, MaxUses: uses,
		Kind: r.PostFormValue("kind"), ApproveAtOnce: r.PostFormValue("approve_at_once") == "1"}
	var res ops.InvitationCodeCreateResult
	if err := c.CallOp(r, ops.OpInvitationCreate, args, &res); err != nil {
		writeResultError(w, failureText(err))
		return
	}
	writeFragmentTemplate(w, addWorkerFragments(), "code_created", codeCreated{
		Name: name, Code: res.Code, Command: res.Command, Expires: formatTime(res.ExpiresAt, "never (unlimited)"),
		Kind: res.Kind, MaxUses: res.MaxUses, ApproveAtOnce: res.ApproveAtOnce, UsageDisclosure: ops.UsageDisclosure,
		Hosted: hostedCodeCommands(server, res.Code, name),
		QR:     newInviteQR(server, res.ID, res.PairingID, res.Code, res.ApproveAtOnce),
	})
}

// smallKeyCreated is what the small_key_created fragment renders: the key,
// once, and no command.
type smallKeyCreated struct {
	Name, Key, Kind, Expires, HubWords string
}

func handleAddWorkerKey(w http.ResponseWriter, r *http.Request, _ OpCaller, _ pageUser) {
	b := oneTimeKeys.Load()
	caller, ok := keyCaller(r)
	if b == nil || !ok {
		writeResultError(w, "This page cannot make invitation keys on this Hub.")
		return
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name != "" && !ops.ValidWorkerName(name) {
		writeResultError(w, "The name can have at most "+strconv.Itoa(ops.MaxWorkerNameLen)+" characters, without spaces or colons.")
		return
	}
	ttl := r.PostFormValue("ttl")
	if ttl == "" {
		ttl = ops.TTL1h
	}
	res, err := b.k.Create(r.Context(), caller, ops.InvitationCreateArgs{
		Mode: ops.InvitationOneTime, TTL: ttl, Name: name, WorkerName: name, Kind: r.PostFormValue("kind"),
	})
	if err != nil {
		writeResultError(w, serviceErrorText(err))
		return
	}
	out := smallKeyCreated{Name: res.Name, Key: res.Key, Kind: res.Kind, Expires: formatTime(res.ExpiresAt, "never")}
	if k, err := identity.ParseInviteKey(res.Key); err == nil {
		out.HubWords = k.Fingerprint.Words()
	}
	writeFragmentTemplate(w, addWorkerFragments(), "small_key_created", out)
}

// CodeRow is one invitation code as the Invitations page lists it. It has no
// secret. Creator is the creator's user id and CreatorName their name (the
// id when the name is not known).
type CodeRow struct {
	ID, PairingID, Label, WorkerName, Creator, CreatorName string
	State, Kind, Uses, Expires, ExpiresAt                  string
	ApproveAtOnce                                          bool
	// CanRevoke is true for a code that can still enroll Workers; Reveal for
	// an unused one, whose code can be shown again (not while an admin acts
	// as another user: only a session acting as itself may).
	CanRevoke, Reveal bool
	// RevealStart is the address that starts the sign-in at the identity
	// provider for this code; empty for a session with a password.
	RevealStart string
}

func codeRow(i ops.InvitationCodeInfo, reveal revealWay) CodeRow {
	row := CodeRow{
		ID: i.ID, PairingID: i.PairingID, Label: i.Label, WorkerName: i.WorkerName, Creator: i.Creator, CreatorName: i.Creator,
		State: i.State,
		Kind:  i.Kind, Uses: strconv.Itoa(i.Uses) + " of " + strconv.Itoa(i.MaxUses),
		Expires: formatTime(i.ExpiresAt, "unlimited"), ExpiresAt: isoTime(i.ExpiresAt), ApproveAtOnce: i.ApproveAtOnce,
		CanRevoke: i.State == ops.InvitationActive,
	}
	// The code of a pre-registration, the only one without a creator, is
	// never shown again (W9).
	row.Reveal = reveal != revealNone && row.CanRevoke && i.Uses == 0 && i.Creator != ""
	if row.Reveal && reveal == revealOIDC {
		row.RevealStart = oidc.RevealStartPath(i.ID)
	}
	return row
}

// revealWay is how the session of a request shows a code again.
type revealWay int

const (
	// revealNone: not at all (an admin acting as another user).
	revealNone revealWay = iota
	// revealPassword: with the password of its local account.
	revealPassword
	// revealOIDC: by signing in again through its identity provider.
	revealOIDC
)

func revealWayOf(r *http.Request) revealWay {
	sess, ok := session.FromContext(r.Context())
	switch {
	case !ok || sess.ActAs != nil:
		return revealNone
	case strings.HasPrefix(sess.AuthMethod, session.AuthMethodOIDCPrefix):
		return revealOIDC
	}
	return revealPassword
}

// codesPage fills the parts of the Invitations page that the codes have: the
// codes (the caller's own; every user's for an admin) and the invitation keys.
func codesPage(r *http.Request, c OpCaller, u pageUser, page *InvitationsPage) error {
	var res ops.InvitationCodeListResult
	if err := c.CallOp(r, ops.OpInvitationList, ops.InvitationCodeListArgs{}, &res); err != nil {
		return err
	}
	way := revealWayOf(r)
	page.RevealOIDC = way == revealOIDC
	// An admin sees every user's codes and keys with their creator: the
	// creator's name, read once (the id when it cannot be read).
	names := map[string]string{}
	if u.Admin {
		var users ops.UsersListResult
		if err := c.CallOp(r, ops.OpUsersList, ops.UsersListArgs{}, &users); err == nil {
			for _, x := range users.Users {
				names[x.ID] = x.Username
			}
		}
	}
	for _, i := range res.Invitations {
		row := codeRow(i, way)
		if n := names[i.Creator]; n != "" {
			row.CreatorName = n
		}
		page.CodeRows = append(page.CodeRows, row)
	}
	b := oneTimeKeys.Load()
	caller, ok := keyCaller(r)
	if b == nil || !ok {
		page.KeysUnavailable = true
		return nil
	}
	keys, err := b.k.List(r.Context(), caller, u.Admin)
	if err != nil {
		page.KeysUnavailable = true
		return nil
	}
	for _, i := range keys.Invitations {
		row := invitationRow(i)
		if n := names[row.CreatorID]; n != "" {
			row.CreatorName = n
		}
		page.Invitations = append(page.Invitations, row)
		if row.Notice != "" && i.Status == ops.InvitationActive {
			page.Notices = append(page.Notices, InvitationNotice{Name: row.Name, Text: row.Notice})
		}
	}
	return nil
}

// codeRevealed is what the code_revealed fragment renders: the code, its QR
// code with the wait panel, and the one line with it, shown again after the
// credential check.
type codeRevealed struct {
	ID, PairingID, Code, Command string
	QR                           *InviteQR
}

func handleInvitationReveal(w http.ResponseWriter, r *http.Request, c OpCaller, _ pageUser) {
	// The password goes to the Hub with this one request and is never kept,
	// logged or rendered again.
	args := ops.InvitationRevealArgs{ID: r.PathValue("id"), Password: r.PostFormValue("password")}
	var res ops.InvitationRevealResult
	if err := c.CallOp(r, ops.OpInvitationReveal, args, &res); err != nil {
		writeResultError(w, failureText(err))
		return
	}
	code, err := identity.ParsePairingCode(res.Code)
	if err != nil {
		writeResultError(w, "The Hub answered with a code that cannot be read.")
		return
	}
	out := codeRevealed{ID: args.ID, PairingID: code.PairingID(), Code: code.String()}
	if server := usableHubURL(r); server != "" {
		out.Command = api.WorkerUpCommand(server, code)
		// The QR code comes with the warning of a code that approves at once
		// from the start: the mode is read as the same user, and without it
		// the answer shows no QR code.
		if atOnce, ok := codeApprovesAtOnce(r, c, args.ID); ok {
			out.QR = newInviteQR(server, args.ID, code.PairingID(), code.String(), atOnce)
		}
	}
	writeFragmentTemplate(w, invitationFragments(), "code_revealed", out)
}

// codeApprovesAtOnce reports whether the invitation code id approves its
// Worker at once, read with invitation_list as the signed-in user; ok is
// false when it cannot be read.
func codeApprovesAtOnce(r *http.Request, c OpCaller, id string) (atOnce, ok bool) {
	var res ops.InvitationCodeListResult
	if err := c.CallOp(r, ops.OpInvitationList, ops.InvitationCodeListArgs{}, &res); err != nil {
		return false, false
	}
	for _, i := range res.Invitations {
		if i.ID == id {
			return i.ApproveAtOnce, true
		}
	}
	return false, false
}

func handleKeyRevoke(w http.ResponseWriter, r *http.Request, _ OpCaller, _ pageUser) {
	b := oneTimeKeys.Load()
	caller, ok := keyCaller(r)
	if b == nil || !ok {
		writeResultError(w, "This page cannot revoke invitation keys on this Hub.")
		return
	}
	id := r.PathValue("id")
	if !ops.ValidUUIDv7(id) {
		writeResultError(w, "That is not an invitation key of this Hub.")
		return
	}
	if err := b.k.Revoke(r.Context(), caller, id); err != nil {
		writeResultError(w, serviceErrorText(err))
		return
	}
	done(w, r, "The invitation key is revoked. Workers that already enrolled are not affected.", ops.WriteResult{})
}

func init() {
	RegisterRoute(Route{Pattern: "POST " + pathAddWorkerCode, Handler: userRoute(handleAddWorkerCode)})
	RegisterRoute(Route{Pattern: "POST " + pathAddWorkerKey, Handler: userRoute(handleAddWorkerKey)})
	RegisterRoute(Route{Pattern: "POST " + pathInvitations + "/{id}/reveal", Handler: userRoute(handleInvitationReveal)})
	RegisterRoute(Route{Pattern: "POST " + pathInvitations + "/keys/{id}/revoke", Handler: userRoute(handleKeyRevoke)})
}
