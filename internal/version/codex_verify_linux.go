//go:build linux && !android

package version

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"

	pbundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	pcommon "github.com/sigstore/protobuf-specs/gen/pb-go/common/v1"
	prekor "github.com/sigstore/protobuf-specs/gen/pb-go/rekor/v1"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

const codexReleaseRepository = "https://github.com/openai/codex"

type codexRekorPayload struct {
	Body           []byte
	IntegratedTime int64
	LogIndex       int64
	LogID          string
}

type codexReleaseBundle struct {
	Signature []byte `json:"base64Signature"`
	Cert      []byte `json:"cert"`
	Rekor     struct {
		Payload              codexRekorPayload
		SignedEntryTimestamp []byte
	} `json:"rekorBundle"`
}

type codexRekorInclusion struct {
	codexRekorPayload
	Verification struct {
		InclusionProof struct {
			LogIndex   int64
			TreeSize   int64
			RootHash   string
			Hashes     []string
			Checkpoint string
		}
	}
}

func parseCodexReleaseBundle(raw []byte) (codexReleaseBundle, error) {
	var b codexReleaseBundle
	if len(raw) > maxBundleSize || json.Unmarshal(raw, &b) != nil || len(b.Signature) == 0 || len(b.Cert) == 0 ||
		len(b.Rekor.SignedEntryTimestamp) == 0 || len(b.Rekor.Payload.Body) == 0 || b.Rekor.Payload.IntegratedTime <= 0 || b.Rekor.Payload.LogIndex < 0 {
		return b, ErrVerification
	}
	return b, nil
}

// CodexReleaseLogIndex gives the public Rekor index needed to complete the
// inclusion proof for an OpenAI Codex legacy release bundle.
func CodexReleaseLogIndex(raw []byte) (int64, error) {
	b, err := parseCodexReleaseBundle(raw)
	return b.Rekor.Payload.LogIndex, err
}

func codexLegacyBundle(raw, record []byte, digest [sha256.Size]byte) (*bundle.Bundle, error) {
	b, err := parseCodexReleaseBundle(raw)
	if err != nil {
		return nil, err
	}
	var proofs map[string]codexRekorInclusion
	if len(record) > maxBundleSize || json.Unmarshal(record, &proofs) != nil || len(proofs) != 1 {
		return nil, ErrVerification
	}
	var entry codexRekorInclusion
	for _, v := range proofs {
		entry = v
	}
	payload := b.Rekor.Payload
	if entry.LogIndex != payload.LogIndex || entry.LogID != payload.LogID || entry.IntegratedTime != payload.IntegratedTime || string(entry.Body) != string(payload.Body) {
		return nil, ErrVerification
	}
	p := entry.Verification.InclusionProof
	logID, idErr := hex.DecodeString(payload.LogID)
	rootHash, hashErr := hex.DecodeString(p.RootHash)
	if idErr != nil || len(logID) != sha256.Size || hashErr != nil || len(rootHash) != sha256.Size ||
		p.TreeSize <= p.LogIndex || p.LogIndex < 0 || p.Checkpoint == "" || len(p.Hashes) > 64 {
		return nil, ErrVerification
	}
	hashes := make([][]byte, len(p.Hashes))
	for i, hash := range p.Hashes {
		decoded, err := hex.DecodeString(hash)
		if err != nil || len(decoded) != sha256.Size {
			return nil, ErrVerification
		}
		hashes[i] = decoded
	}
	block, remainder := pem.Decode(b.Cert)
	if block == nil || block.Type != "CERTIFICATE" || len(remainder) != 0 {
		return nil, ErrVerification
	}
	entryProof := &prekor.TransparencyLogEntry{
		LogIndex: payload.LogIndex, LogId: &pcommon.LogId{KeyId: logID},
		KindVersion:    &prekor.KindVersion{Kind: "hashedrekord", Version: "0.0.1"},
		IntegratedTime: payload.IntegratedTime, CanonicalizedBody: payload.Body,
		InclusionPromise: &prekor.InclusionPromise{SignedEntryTimestamp: b.Rekor.SignedEntryTimestamp},
		InclusionProof: &prekor.InclusionProof{LogIndex: p.LogIndex, RootHash: rootHash, TreeSize: p.TreeSize,
			Hashes: hashes, Checkpoint: &prekor.Checkpoint{Envelope: p.Checkpoint}},
	}
	return bundle.NewBundle(&pbundle.Bundle{
		MediaType: "application/vnd.dev.sigstore.bundle.v0.3+json",
		VerificationMaterial: &pbundle.VerificationMaterial{
			Content:     &pbundle.VerificationMaterial_Certificate{Certificate: &pcommon.X509Certificate{RawBytes: block.Bytes}},
			TlogEntries: []*prekor.TransparencyLogEntry{entryProof},
		},
		Content: &pbundle.Bundle_MessageSignature{MessageSignature: &pcommon.MessageSignature{
			MessageDigest: &pcommon.HashOutput{Algorithm: pcommon.HashAlgorithm_SHA2_256, Digest: digest[:]}, Signature: b.Signature,
		}},
	})
}

// VerifyCodexRelease verifies a bounded release asset against the exact OpenAI
// workflow and release, using the public TUF trust root and a Rekor proof.
func VerifyCodexRelease(ctx context.Context, cacheDir, release string, digest [sha256.Size]byte, artifact io.Reader, signature, record []byte) error {
	trusted, err := (TUFTrustedRoot{Dir: cacheDir}).TrustedMaterial(ctx, false)
	if err != nil {
		return err
	}
	return verifyCodexRelease(trusted, release, digest, artifact, signature, record)
}

func verifyCodexRelease(trusted root.TrustedMaterial, release string, digest [sha256.Size]byte, artifact io.Reader, signature, record []byte) error {
	v, err := ParseVersion(release)
	if err != nil || v.IsPrerelease() || v.String() != "v"+release {
		return ErrVerification
	}
	b, err := codexLegacyBundle(signature, record, digest)
	if err != nil {
		return err
	}
	if err := requireInclusionProofs(b); err != nil {
		return err
	}
	ref := SourceRef("rust-v" + release)
	id := Identity{SubjectAlternativeName: codexReleaseRepository + "/.github/workflows/rust-release.yml@" + ref,
		Issuer: OIDCIssuer, SourceRef: ref, SourceRepositoryURI: codexReleaseRepository}
	certID, err := verify.NewCertificateIdentity(
		verify.SubjectAlternativeNameMatcher{SubjectAlternativeName: id.SubjectAlternativeName},
		verify.IssuerMatcher{Issuer: id.Issuer},
		certificate.Extensions{SourceRepositoryRef: id.SourceRef, SourceRepositoryURI: id.SourceRepositoryURI},
	)
	if err != nil {
		return err
	}
	verifier, err := verify.NewVerifier(trusted, verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err != nil {
		return err
	}
	result, err := verifier.Verify(b, verify.NewPolicy(verify.WithArtifact(artifact), verify.WithCertificateIdentity(certID)))
	if err != nil {
		return err
	}
	if result.Signature == nil || result.Signature.Certificate == nil {
		return errors.New("the Codex release is not signed with a certificate")
	}
	return CheckIdentity(*result.Signature.Certificate, id)
}
