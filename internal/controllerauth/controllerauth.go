// Package controllerauth signs and verifies the statements exchanged with the
// Android controller (proto/controller.go): the Hub's short-lived operation
// authorizations (Ed25519, the operational key, purpose controller-op, with
// the key's Hub certificate) and the controller's own statements (ECDSA P-256
// from the Android Keystore over "minion/v1/<purpose>" 0x00 payload).
//
// The controller (android/controller, Authorization.kt) implements the same
// verification of an authorization; the golden vectors of its unit tests are
// made with this package (TestGoldenVectors).
package controllerauth

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// Limits and timings.
const (
	// MaxPayload bounds a statement's payload.
	MaxPayload = 8 << 10
	// MaxKey bounds a public key (an SPKI of P-256 is 91 bytes).
	MaxKey = 512
	// InstallTTL is how long a managed install authorization is valid.
	InstallTTL = 5 * time.Minute
	// WorkerUpdateTTL keeps an update within the Worker's managed restart hold.
	WorkerUpdateTTL = 2 * time.Minute
	// PackagesTTL is how long a package operation authorization is valid.
	PackagesTTL = 2 * time.Minute
	// ClockSkew is the tolerance of the controller's clock for issued_at.
	ClockSkew = 10 * time.Minute
	// NonceLen is the length of a facts nonce.
	NonceLen = 16
	// MaxSigners bounds the signer list.
	MaxSigners = 8
)

// Errors.
var (
	ErrMalformed    = errors.New("controllerauth: malformed statement")
	ErrSignature    = errors.New("controllerauth: the signature does not verify")
	ErrExpired      = errors.New("controllerauth: the authorization is outside its validity")
	ErrBindingMatch = errors.New("controllerauth: the authorization is for another controller, Worker or job")
)

var (
	hexDigest   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	packageName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
	idText      = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
)

// ValidPackageName reports whether s is an Android package name (at least
// two segments, each starting with a letter), at most 255 bytes.
func ValidPackageName(s string) bool { return len(s) <= 255 && packageName.MatchString(s) }

// ValidDigest reports whether s is a lower-case hex SHA-256.
func ValidDigest(s string) bool { return hexDigest.MatchString(s) }

// KeyID is the SHA-256 (lower-case hex) of a public key's DER bytes.
func KeyID(spki []byte) string {
	d := sha256.Sum256(spki)
	return hex.EncodeToString(d[:])
}

// ParseKey parses a controller public key: an X.509 SubjectPublicKeyInfo of
// an ECDSA P-256 key.
func ParseKey(spki []byte) (*ecdsa.PublicKey, error) {
	if len(spki) == 0 || len(spki) > MaxKey {
		return nil, ErrMalformed
	}
	k, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, ErrMalformed
	}
	ec, ok := k.(*ecdsa.PublicKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, ErrMalformed
	}
	return ec, nil
}

// ControllerMessage is what the controller signs for purpose:
// "minion/v1/" + purpose + 0x00 + payload.
func ControllerMessage(purpose string, payload []byte) []byte {
	msg := make([]byte, 0, len("minion/v1/")+len(purpose)+1+len(payload))
	msg = append(msg, "minion/v1/"...)
	msg = append(msg, purpose...)
	msg = append(msg, 0)
	return append(msg, payload...)
}

// VerifyController checks a controller statement for purpose with the
// controller key spki (SHA256withECDSA, ASN.1 signature).
func VerifyController(spki []byte, purpose string, s *proto.ControllerSigned) error {
	if s == nil || len(s.Payload) == 0 || len(s.Payload) > MaxPayload || len(s.Sig) == 0 || len(s.Sig) > 128 {
		return ErrMalformed
	}
	k, err := ParseKey(spki)
	if err != nil {
		return err
	}
	d := sha256.Sum256(ControllerMessage(purpose, s.Payload))
	if !ecdsa.VerifyASN1(k, d[:], s.Sig) {
		return ErrSignature
	}
	return nil
}

// SignController signs payload for purpose with a controller key (tests and
// the Go side of the golden vectors; the real controller signs in Kotlin).
func SignController(priv *ecdsa.PrivateKey, purpose string, payload []byte) (*proto.ControllerSigned, error) {
	d := sha256.Sum256(ControllerMessage(purpose, payload))
	sig, err := ecdsa.SignASN1(nil, priv, d[:])
	if err != nil {
		return nil, err
	}
	return &proto.ControllerSigned{Payload: payload, Sig: sig}, nil
}

func strictDecode(payload []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return ErrMalformed
	}
	if dec.More() {
		return ErrMalformed
	}
	return nil
}

func validSigners(s []string) bool {
	if len(s) == 0 || len(s) > MaxSigners {
		return false
	}
	for _, x := range s {
		if !ValidDigest(x) {
			return false
		}
	}
	return true
}

// DecodeEnroll verifies an enrollment statement with the key it carries
// (proof of possession) and returns its payload.
func DecodeEnroll(s *proto.ControllerSigned) (proto.ControllerEnrollPayload, error) {
	var p proto.ControllerEnrollPayload
	if s == nil || len(s.Payload) > MaxPayload {
		return p, ErrMalformed
	}
	if err := strictDecode(s.Payload, &p); err != nil {
		return p, err
	}
	if p.V != 1 || p.Binding == "" || len(p.Binding) > 128 || len(p.HubRoot) != ed25519.PublicKeySize ||
		!ValidPackageName(p.Package) || p.VersionCode <= 0 {
		return p, ErrMalformed
	}
	if err := VerifyController(p.Key, proto.ControllerPurposeEnroll, s); err != nil {
		return p, err
	}
	return p, nil
}

// DecodeFacts verifies the facts of a managed install with the enrolled
// controller key and returns them.
func DecodeFacts(spki []byte, s *proto.ControllerSigned) (proto.ControllerFactsPayload, error) {
	var p proto.ControllerFactsPayload
	if err := VerifyController(spki, proto.ControllerPurposeFacts, s); err != nil {
		return p, err
	}
	if err := strictDecode(s.Payload, &p); err != nil {
		return p, err
	}
	if p.V != 1 || !idText.MatchString(p.JobID) || len(p.Nonce) != NonceLen || !ValidPackageName(p.Package) ||
		p.VersionCode <= 0 || !validSigners(p.Signers) || !ValidDigest(p.SHA256) || p.Size <= 0 ||
		p.KeyID != KeyID(spki) || len(p.VersionName) > 100 {
		return p, ErrMalformed
	}
	return p, nil
}

// DecodeResult verifies a controller result with the enrolled controller key
// and returns it.
func DecodeResult(spki []byte, s *proto.ControllerSigned) (proto.ControllerResultPayload, error) {
	var p proto.ControllerResultPayload
	if err := VerifyController(spki, proto.ControllerPurposeResult, s); err != nil {
		return p, err
	}
	if err := strictDecode(s.Payload, &p); err != nil {
		return p, err
	}
	if p.V != 1 || !idText.MatchString(p.ID) || p.KeyID != KeyID(spki) || p.Outcome == "" ||
		(p.Op != proto.ControllerOpInstall && p.Op != proto.ControllerOpPackages && p.Op != proto.ControllerOpWorkerUpdate) ||
		(p.Op == proto.ControllerOpInstall && p.Package == proto.ControllerWorkerPackage) ||
		(p.Op == proto.ControllerOpWorkerUpdate && (p.Package != proto.ControllerWorkerPackage || p.Generation < 1 ||
			p.VersionCode <= 0 || !ValidDigest(p.SHA256))) {
		return p, ErrMalformed
	}
	return p, nil
}

// SignOp signs an operation authorization with the Hub's operational key and
// attaches the key's certificate.
func SignOp(op *identity.Key, cert *identity.HubCert, p proto.ControllerOpPayload) (*proto.ControllerAuthorization, error) {
	if op == nil || cert == nil {
		return nil, errors.New("controllerauth: no operational key")
	}
	if !bytes.Equal(cert.OpPub, op.Public()) {
		return nil, errors.New("controllerauth: the certificate is not the operational key's")
	}
	if err := checkOp(p); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	sig, err := op.Sign(identity.PurposeControllerOp, payload)
	if err != nil {
		return nil, err
	}
	return &proto.ControllerAuthorization{Payload: payload, Sig: sig, HubCert: cert.Bytes()}, nil
}

func checkOp(p proto.ControllerOpPayload) error {
	switch {
	case p.V != 1 || p.WorkerID == "" || p.Binding == "" || !ValidDigest(p.KeyID) || !idText.MatchString(p.ID):
		return ErrMalformed
	case p.IssuedAtMS <= 0 || p.TTLMS <= 0 || p.TTLMS > int64(InstallTTL/time.Millisecond):
		return ErrMalformed
	}
	switch p.Op {
	case proto.ControllerOpInstall, proto.ControllerOpWorkerUpdate:
		if len(p.Nonce) != NonceLen || !ValidPackageName(p.Package) || p.VersionCode <= 0 || !validSigners(p.Signers) ||
			!ValidDigest(p.SHA256) || p.Size <= 0 {
			return ErrMalformed
		}
		if (p.Op == proto.ControllerOpWorkerUpdate) != (p.Package == proto.ControllerWorkerPackage) ||
			(p.Op == proto.ControllerOpWorkerUpdate && (p.Intent != "update_only" || p.Generation < 1 ||
				p.TTLMS > WorkerUpdateTTL.Milliseconds())) {
			return ErrMalformed
		}
	case proto.ControllerOpEnrolled:
		if p.Package != "" || p.Action != "" || p.SHA256 != "" {
			return ErrMalformed
		}
	case proto.ControllerOpPackages:
		if !ValidPackageAction(p.Action) || (p.Package != "" && !ValidPackageName(p.Package)) ||
			(PackageActionNeedsPackage(p.Action) && p.Package == "") {
			return ErrMalformed
		}
	default:
		return ErrMalformed
	}
	return nil
}

// Package actions of device_packages.
const (
	PackagesList    = "list"
	PackagesHide    = "hide"
	PackagesUnhide  = "unhide"
	PackagesDisable = "disable"
	PackagesEnable  = "enable"
	PackagesPower   = "power"
)

// ValidPackageAction reports whether a is a package action.
func ValidPackageAction(a string) bool {
	switch a {
	case PackagesList, PackagesHide, PackagesUnhide, PackagesDisable, PackagesEnable, PackagesPower:
		return true
	}
	return false
}

// PackageActionNeedsPackage reports whether action a names a package.
func PackageActionNeedsPackage(a string) bool {
	switch a {
	case PackagesHide, PackagesUnhide, PackagesDisable, PackagesEnable:
		return true
	}
	return false
}

// VerifyOp is the controller's check of an authorization, in Go: the Hub
// certificate against the pinned root and its validity window, the
// signature of its operational key, the payload's shape and validity at
// nowMS (with ClockSkew for the controller's clock). The caller compares the
// payload's binding with its own facts ([MatchInstall]).
func VerifyOp(root ed25519.PublicKey, a *proto.ControllerAuthorization, nowMS int64) (proto.ControllerOpPayload, error) {
	var p proto.ControllerOpPayload
	if a == nil || len(a.Payload) == 0 || len(a.Payload) > MaxPayload {
		return p, ErrMalformed
	}
	cert, err := identity.ParseHubCert(a.HubCert)
	if err != nil {
		return p, ErrMalformed
	}
	if err := cert.Verify(root); err != nil {
		return p, ErrSignature
	}
	if err := cert.CheckWindow(nowMS); err != nil {
		return p, ErrExpired
	}
	if err := identity.Verify(cert.OpPub, identity.PurposeControllerOp, a.Payload, a.Sig); err != nil {
		return p, ErrSignature
	}
	if err := strictDecode(a.Payload, &p); err != nil {
		return p, err
	}
	if err := checkOp(p); err != nil {
		return p, err
	}
	skew := ClockSkew.Milliseconds()
	expires := p.IssuedAtMS + p.TTLMS
	if p.Op != proto.ControllerOpWorkerUpdate {
		expires += skew
	}
	if nowMS < p.IssuedAtMS-skew || nowMS > expires {
		return p, ErrExpired
	}
	return p, nil
}

// MatchInstall compares an install authorization with the facts the
// controller signed: the same job, generation, nonce, key, package, version,
// signers, digest and size.
func MatchInstall(p proto.ControllerOpPayload, f proto.ControllerFactsPayload, workerID, binding string) error {
	op := proto.ControllerOpInstall
	if f.Package == proto.ControllerWorkerPackage {
		op = proto.ControllerOpWorkerUpdate
	}
	if p.Op != op || p.ID != f.JobID || p.Generation != f.Generation || !bytes.Equal(p.Nonce, f.Nonce) ||
		p.KeyID != f.KeyID || p.Package != f.Package || p.VersionCode != f.VersionCode ||
		strings.Join(p.Signers, ",") != strings.Join(f.Signers, ",") || p.SHA256 != f.SHA256 || p.Size != f.Size ||
		p.WorkerID != workerID || p.Binding != binding {
		return ErrBindingMatch
	}
	return nil
}

// HashBinding is how the Hub stores a binding secret: SHA-256, hex.
func HashBinding(secret string) string {
	d := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(d[:])
}

// Describe is a short text for an error of this package.
func Describe(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrSignature):
		return "the controller's signature does not verify"
	case errors.Is(err, ErrExpired):
		return "the authorization expired"
	case errors.Is(err, ErrBindingMatch):
		return "the statement is for another job or controller"
	}
	return fmt.Sprintf("a malformed controller statement (%v)", err)
}

// CanonicalResultDigest is the SHA-256 (lower-case hex) of the canonical
// bytes of a package operation result (ops.DevicePackagesResult.Canonical,
// Gate B #7). The controller writes the bytes once and signs their digest
// (proto.ControllerResultPayload.ResultSHA256); the Hub hashes the relayed
// bytes, compares and decodes them, so neither side re-encodes anything.
func CanonicalResultDigest(canonical []byte) string {
	d := sha256.Sum256(canonical)
	return hex.EncodeToString(d[:])
}
