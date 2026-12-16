package proto

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"testing"
)

var testNonce = base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

func pendingLogin(s *RegisterSignIn) RegisterPending {
	return RegisterPending{Type: TypeRegisterPending, RequestID: "8f3k2m", RequestNonce: testNonce, State: RegisterAwaitingLogin, SignIn: s}
}

// TestRegisterHandshakeFrames: the wire form of register.pending and
// register.choose, and the members each state and sign-in method require.
func TestRegisterHandshakeFrames(t *testing.T) {
	device := &RegisterSignIn{Method: SignInDevice, VerificationURI: "https://idp.example/device",
		VerificationURIComplete: "https://idp.example/device?user_code=WDJB-MJHT", UserCode: "WDJB-MJHT", ExpiresIn: 600}
	approval := RegisterPending{Type: TypeRegisterPending, RequestID: "8f3k2m", RequestNonce: testNonce,
		State: RegisterAwaitingApproval, Identity: "alice@example.com", ApproveURL: "https://hub.example/register/8f3k2m"}
	choice := RegisterPending{Type: TypeRegisterPending, RequestID: "8f3k2m", RequestNonce: testNonce, State: RegisterAwaitingLogin,
		Providers: []RegisterProvider{{ID: "default", Name: "authentik"}, {ID: "kc", Name: "Keycloak"}}}

	for name, tc := range map[string]struct {
		frame RegisterPending
		wire  string
	}{
		"device sign-in": {pendingLogin(device), `{"type":"register.pending","request_id":"8f3k2m","request_nonce":"` + testNonce +
			`","state":"awaiting_login","signin":{"method":"device","verification_uri":"https://idp.example/device",` +
			`"verification_uri_complete":"https://idp.example/device?user_code=WDJB-MJHT","user_code":"WDJB-MJHT","expires_in":600}}`},
		"page sign-in": {pendingLogin(&RegisterSignIn{Method: SignInPage, URL: "https://hub.example/register/8f3k2m"}),
			`{"type":"register.pending","request_id":"8f3k2m","request_nonce":"` + testNonce +
				`","state":"awaiting_login","signin":{"method":"page","url":"https://hub.example/register/8f3k2m"}}`},
		"provider choice": {choice, `{"type":"register.pending","request_id":"8f3k2m","request_nonce":"` + testNonce +
			`","state":"awaiting_login","providers":[{"id":"default","name":"authentik"},{"id":"kc","name":"Keycloak"}]}`},
		"awaiting approval": {approval, `{"type":"register.pending","request_id":"8f3k2m","request_nonce":"` + testNonce +
			`","state":"awaiting_approval","identity":"alice@example.com","approve_url":"https://hub.example/register/8f3k2m"}`},
	} {
		t.Run(name, func(t *testing.T) {
			if err := tc.frame.Check(); err != nil {
				t.Fatalf("Check: %v", err)
			}
			body, err := EncodeFrame(StreamFrameLimit, tc.frame)
			if err != nil {
				t.Fatal(err)
			}
			if string(body[4:]) != tc.wire {
				t.Errorf("wire\n%s\nwant\n%s", body[4:], tc.wire)
			}
			var back RegisterPending
			if err := DecodeFrame(body[4:], &back); err != nil || back.Check() != nil {
				t.Fatalf("decode %+v: %v", back, err)
			}
		})
	}

	// The device sign-in without the address that holds the code is complete.
	short := *device
	short.VerificationURIComplete = ""
	if err := pendingLogin(&short).Check(); err != nil {
		t.Errorf("device sign-in without verification_uri_complete: %v", err)
	}

	bad := map[string]RegisterPending{}
	add := func(name string, f func(*RegisterPending)) {
		p := pendingLogin(&RegisterSignIn{Method: SignInDevice, VerificationURI: "https://idp.example/device", UserCode: "WDJB-MJHT", ExpiresIn: 600})
		f(&p)
		bad[name] = p
	}
	add("wrong type", func(p *RegisterPending) { p.Type = TypeWelcome })
	add("no request id", func(p *RegisterPending) { p.RequestID = "" })
	add("short nonce", func(p *RegisterPending) { p.RequestNonce = base64.RawURLEncoding.EncodeToString(make([]byte, 16)) })
	add("padded nonce", func(p *RegisterPending) { p.RequestNonce = base64.URLEncoding.EncodeToString(make([]byte, 32)) })
	add("nonce with a line break", func(p *RegisterPending) { p.RequestNonce = testNonce[:20] + "\n" + testNonce[20:] })
	add("unknown state", func(p *RegisterPending) { p.State = "approved" })
	add("providers and sign-in", func(p *RegisterPending) { p.Providers = choice.Providers })
	add("neither providers nor sign-in", func(p *RegisterPending) { p.SignIn = nil })
	add("provider without name", func(p *RegisterPending) {
		p.SignIn, p.Providers = nil, []RegisterProvider{{ID: "kc"}}
	})
	add("unknown method", func(p *RegisterPending) { p.SignIn.Method = "sms" })
	add("device without code", func(p *RegisterPending) { p.SignIn.UserCode = "" })
	add("device without lifetime", func(p *RegisterPending) { p.SignIn.ExpiresIn = 0 })
	add("device address not a web address", func(p *RegisterPending) { p.SignIn.VerificationURI = "javascript:alert(1)" })
	add("device code address not a web address", func(p *RegisterPending) { p.SignIn.VerificationURIComplete = "file:///etc/passwd" })
	add("page without address", func(p *RegisterPending) { p.SignIn = &RegisterSignIn{Method: SignInPage} })
	add("page address without host", func(p *RegisterPending) { p.SignIn = &RegisterSignIn{Method: SignInPage, URL: "https:///register"} })
	bad["approval without account"] = func() RegisterPending { a := approval; a.Identity = ""; return a }()
	bad["approval without address"] = func() RegisterPending { a := approval; a.ApproveURL = ""; return a }()
	bad["approval address of another scheme"] = func() RegisterPending { a := approval; a.ApproveURL = "minion://approve"; return a }()
	for name, f := range bad {
		if err := f.Check(); err == nil || err.Code != CodeInvalidArgument {
			t.Errorf("%s: Check = %v, want invalid_argument", name, err)
		}
	}

	// register.choose names one provider.
	body, err := EncodeFrame(StreamFrameLimit, RegisterChoose{Type: TypeRegisterChoose, ProviderID: "kc"})
	if err != nil || string(body[4:]) != `{"type":"register.choose","provider_id":"kc"}` {
		t.Fatalf("register.choose wire %s, %v", body, err)
	}
	var ch RegisterChoose
	if err := json.Unmarshal(body[4:], &ch); err != nil || ch.Check() != nil {
		t.Fatalf("register.choose %+v: %v", ch, err)
	}
	for _, c := range []RegisterChoose{{Type: TypeRegisterChoose}, {Type: TypeRegisterPending, ProviderID: "kc"}} {
		if c.Check() == nil {
			t.Errorf("register.choose %+v accepted", c)
		}
	}
	if TypeRegisterPending != "register.pending" || TypeRegisterChoose != "register.choose" {
		t.Error("the frame type names are wire format")
	}
}

// TestRegisterHandshakeFeatureIsAnnounceable: the feature of epic E2 has its
// wire name and passes the filter of the signed hello.
func TestRegisterHandshakeFeatureIsAnnounceable(t *testing.T) {
	if FeatureRegister != "register" {
		t.Fatalf("FeatureRegister = %q: the name is wire format", FeatureRegister)
	}
	got := NormaliseFeatures([]string{FeatureRegister, FeatureEnrollCode})
	if !slices.Equal(got, []string{FeatureEnrollCode, FeatureRegister}) || !HasFeature(got, FeatureRegister) {
		t.Fatalf("NormaliseFeatures = %v", got)
	}
}

// registrationCodes are the codes of the Worker registration (epic E2,
// 0.28.0), declared before the access map codes.
var registrationCodes = map[Code]int{
	CodeRegistrationDisabled: 403, CodeSignInRefused: 403, CodeTooManyOpenRequests: 429,
	CodeRegistrationRejected: 403, CodeRegistrationExpired: 410, CodeClientUpdateRequired: 426,
	CodeConfirmationCodeWrong: 403,
}

// TestRegisterHandshakeCodes: the registration codes are declared before the
// access map codes, with their wire names and statuses, and the reasons of a
// refused sign-in are fixed tokens.
func TestRegisterHandshakeCodes(t *testing.T) {
	names := map[Code]string{
		CodeRegistrationDisabled: "registration_disabled", CodeSignInRefused: "signin_refused",
		CodeTooManyOpenRequests: "too_many_open_requests", CodeRegistrationRejected: "registration_rejected",
		CodeRegistrationExpired: "registration_expired", CodeClientUpdateRequired: "client_update_required",
		CodeConfirmationCodeWrong: "confirmation_code_wrong",
	}
	all := Codes()
	all = all[:len(all)-len(accessMapCodes)-len(callProofCodes)]
	for _, c := range all[len(all)-len(registrationCodes):] {
		st, ok := registrationCodes[c]
		if !ok || HTTPStatus(c) != st {
			t.Errorf("code %q among the last %d: registration code %t, status %d", c, len(registrationCodes), ok, HTTPStatus(c))
		}
		if names[c] != string(c) {
			t.Errorf("code %q: the wire name is %q", c, names[c])
		}
	}
	if SignInRefusedDomain != "domain_not_allowed" || SignInRefusedEmailUnverified != "email_not_verified" ||
		SignInRefusedAtProvider != "access_denied" {
		t.Error("the reasons of signin_refused are wire format")
	}
}

// D7: the optional provider name and request deadline; a deadline that is
// no RFC 3339 time is refused.
func TestRegisterPendingOptionalMetadata(t *testing.T) {
	nonce := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	f := RegisterPending{Type: TypeRegisterPending, RequestID: "r1", RequestNonce: nonce, State: RegisterAwaitingApproval,
		Identity: "a@example.com", ApproveURL: "https://hub.example/register/r1"}
	if err := f.Check(); err != nil {
		t.Fatalf("without metadata: %v", err)
	}
	f.ProviderName, f.RequestExpiresAt = "Example ID", "2026-12-20T10:00:00.000Z"
	if err := f.Check(); err != nil {
		t.Fatalf("with metadata: %v", err)
	}
	f.RequestExpiresAt = "next week"
	if err := f.Check(); err == nil {
		t.Fatal("a bad deadline was accepted")
	}
}
