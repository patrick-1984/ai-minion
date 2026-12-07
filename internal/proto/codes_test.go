package proto

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var snakeCase = regexp.MustCompile(`^[a-z]+(_[a-z]+)*$`)

// required is the list named in Story 1.2.
var required = []string{
	"unsupported_op", "proto_incompatible", "frame_too_large", "not_enrolled", "revoked",
	"unauthenticated", "forbidden", "not_found", "conflict", "rate_limited", "invalid_argument",
	"invite_invalid", "invite_expired", "invite_exhausted", "pairing_code_invalid",
	"pairing_id_collision", "pairing_attempts_exceeded", "already_paired", "worker_offline",
	"target_not_found", "pane_changed", "busy", "shell_pane", "dialog_open", "preview_only",
	"not_shared", "message_too_large", "pipe_rate_limited", "pipe_budget_exceeded",
	"schema_too_new", "untrusted_peer", "internal",
}

func TestRequiredCodesDeclared(t *testing.T) {
	for _, c := range required {
		if !Code(c).Known() {
			t.Errorf("code %q is not declared", c)
		}
	}
}

func TestEveryCodeIsSnakeCaseWithDescriptionAndStatus(t *testing.T) {
	seen := map[Code]bool{}
	for _, c := range Codes() {
		if seen[c] {
			t.Errorf("duplicate code %q", c)
		}
		seen[c] = true
		if !snakeCase.MatchString(string(c)) {
			t.Errorf("code %q is not snake_case", c)
		}
		d := c.Description()
		if d == "" || strings.Contains(d, "\n") || !strings.HasSuffix(d, ".") {
			t.Errorf("code %q: description %q must be one non-empty sentence line", c, d)
		}
		st := HTTPStatus(c)
		if st < 400 || st > 599 || http.StatusText(st) == "" {
			t.Errorf("code %q: HTTP status %d is not a known error status", c, st)
		}
	}
	if len(seen) < len(required) {
		t.Fatalf("only %d codes", len(seen))
	}
}

func TestHTTPStatusSelected(t *testing.T) {
	want := map[Code]int{
		CodeUnauthenticated: 401, CodeForbidden: 403, CodeNotFound: 404, CodeConflict: 409,
		CodeRateLimited: 429, CodeInvalidArgument: 400, CodeFrameTooLarge: 413, CodeInternal: 500,
	}
	for c, s := range want {
		if got := HTTPStatus(c); got != s {
			t.Errorf("HTTPStatus(%s) = %d, want %d", c, got, s)
		}
	}
	if HTTPStatus("no_such_code") != 500 || Code("no_such_code").Known() || Code("no_such_code").Description() != "" {
		t.Error("unknown code handling")
	}
}

// TestConstantsMatchTable parses codes.go and checks that the set of constants
// declared with type Code equals the set of values in the registry returned by
// Codes(): every constant has a table row, every row has a constant, and no
// two constants share a value.
func TestConstantsMatchTable(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "codes.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	consts := map[string]string{} // value -> first constant name
	for _, decl := range file.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			if id, ok := vs.Type.(*ast.Ident); !ok || id.Name != "Code" {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					t.Errorf("constant %s has no value", name.Name)
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Errorf("constant %s must be a string literal", name.Name)
					continue
				}
				val, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Errorf("constant %s: %v", name.Name, err)
					continue
				}
				if prev, dup := consts[val]; dup {
					t.Errorf("constants %s and %s share the value %q", prev, name.Name, val)
					continue
				}
				consts[val] = name.Name
			}
		}
	}
	if len(consts) == 0 {
		t.Fatal("no Code constants found in codes.go")
	}
	table := map[string]bool{}
	for _, c := range Codes() {
		table[string(c)] = true
		if _, ok := consts[string(c)]; !ok {
			t.Errorf("table entry %q has no Code constant", c)
		}
	}
	for val, name := range consts {
		if !table[val] {
			t.Errorf("constant %s (%q) has no row in the code table", name, val)
		}
		if !Code(val).Known() || HTTPStatus(Code(val)) == 500 && val != "internal" {
			t.Errorf("constant %s (%q) is not resolvable through Known/HTTPStatus", name, val)
		}
	}
}

func TestHubCertExpiredIsA503(t *testing.T) {
	if !CodeHubCertExpired.Known() || HTTPStatus(CodeHubCertExpired) != 503 || CodeHubCertExpired.String() != "hub_cert_expired" {
		t.Fatalf("hub_cert_expired: known=%v status=%d", CodeHubCertExpired.Known(), HTTPStatus(CodeHubCertExpired))
	}
}

// The codes of 0.7.0 from both sides of the identity work: hub_cert_expired
// (protocol 3.0) and the four codes of the identity operations.
func TestHubIdentityCodesAreDeclaredAfterTheOlderOnes(t *testing.T) {
	want := map[Code]int{
		CodeHubCertExpired: 503, CodeReauthRequired: 403, CodeReauthUnavailable: 403,
		CodeTLSRequired: 403, CodePassphraseInvalid: 403,
	}
	all := Codes()
	// The tray codes of 0.15.0 (paused, new_sessions_blocked), the file
	// transfer codes of 0.24.0, the registration codes of 0.28.0, the access
	// map codes and the caller proof codes follow them.
	all = all[:len(all)-len(trayCodes)-len(fileCodes)-len(registrationCodes)-len(accessMapCodes)-len(callProofCodes)]
	tail := all[len(all)-len(want):]
	for _, c := range tail {
		st, ok := want[c]
		if !ok {
			t.Errorf("code %q is among the last %d codes, want only the 0.7.0 codes", c, len(want))
			continue
		}
		if HTTPStatus(c) != st {
			t.Errorf("code %q: status %d, want %d", c, HTTPStatus(c), st)
		}
	}
	if tail[0] != CodeHubCertExpired {
		t.Errorf("the 0.7.0 codes start with %q, want hub_cert_expired", tail[0])
	}
}

// trayCodes are the codes of the tray work (0.15.0), declared before the file
// transfer codes.
var trayCodes = map[Code]int{CodePaused: 503, CodeNewSessionsBlocked: 403}

func TestTrayCodesAreDeclaredBeforeTheFileCodes(t *testing.T) {
	all := Codes()
	all = all[:len(all)-len(fileCodes)-len(registrationCodes)-len(accessMapCodes)-len(callProofCodes)]
	for _, c := range all[len(all)-len(trayCodes):] {
		st, ok := trayCodes[c]
		if !ok || HTTPStatus(c) != st {
			t.Errorf("code %q among the last %d: tray code %t, status %d", c, len(trayCodes), ok, HTTPStatus(c))
		}
	}
}

// fileCodes are the codes of the file transfer (files.v1, 0.24.0) with the
// HTTP statuses of BRD section 5.10, declared before the registration codes.
var fileCodes = map[Code]int{
	CodeFilesDisabled: 403, CodeFilesRootUnknown: 409, CodeFilesRootRefused: 403,
	CodePathOutsideRoot: 400, CodePathProtected: 403, CodePathSensitive: 403,
	CodeFileTypeRefused: 403, CodeTransferTooLarge: 413, CodeIntegrityFailed: 502,
	CodeTransferExpired: 410,
}

// accessMapCodes are the codes of the access map (epic E4), declared after
// the registration codes and before the caller proof codes.
var accessMapCodes = map[Code]int{CodeNotReady: 503, CodeAccessWithdrawn: 403}

// callProofCodes are the codes of the signed Worker calls (epic E5), declared
// last.
var callProofCodes = map[Code]int{CodeCallerProofRequired: 403, CodeCallerProofInvalid: 403, CodeCallerProofReplayed: 403}

func TestFileCodesAreDeclaredLastWithTheirStatuses(t *testing.T) {
	names := map[Code]string{
		CodeFilesDisabled: "files_disabled", CodeFilesRootUnknown: "files_root_unknown",
		CodeFilesRootRefused: "files_root_refused", CodePathOutsideRoot: "path_outside_root",
		CodePathProtected: "path_protected", CodePathSensitive: "path_sensitive",
		CodeFileTypeRefused: "file_type_refused", CodeTransferTooLarge: "transfer_too_large",
		CodeIntegrityFailed: "integrity_failed", CodeTransferExpired: "transfer_expired",
	}
	all := Codes()
	all = all[:len(all)-len(registrationCodes)-len(accessMapCodes)-len(callProofCodes)]
	for _, c := range all[len(all)-len(fileCodes):] {
		st, ok := fileCodes[c]
		if !ok || HTTPStatus(c) != st {
			t.Errorf("code %q among the last %d: file code %t, status %d", c, len(fileCodes), ok, HTTPStatus(c))
		}
		if names[c] != string(c) {
			t.Errorf("code %q: the wire name is %q", c, names[c])
		}
	}
}
