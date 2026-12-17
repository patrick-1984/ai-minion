//go:build linux && !android

package version

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/bundle"
)

func TestCodexStandaloneReleaseAuthenticity(t *testing.T) {
	const release = "0.178.0"
	ref := SourceRef("rust-v" + release)
	artifact := []byte("synthetic standalone package")
	f := newFakeSigstore(t)
	signed := f.sign(t, artifact, signSpec{
		SAN:    codexReleaseRepository + "/.github/workflows/rust-release.yml@" + ref,
		Issuer: OIDCIssuer, Ref: ref, RepoURI: codexReleaseRepository, At: fixtureEpoch,
	})
	var modern bundle.Bundle
	if err := modern.UnmarshalJSON(signed); err != nil {
		t.Fatal(err)
	}
	material := modern.GetVerificationMaterial()
	entry := material.GetTlogEntries()[0]
	var legacy codexReleaseBundle
	legacy.Cert = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: material.GetCertificate().GetRawBytes()})
	legacy.Signature = modern.GetMessageSignature().GetSignature()
	legacy.Rekor.Payload = codexRekorPayload{Body: entry.GetCanonicalizedBody(), IntegratedTime: entry.GetIntegratedTime(),
		LogIndex: entry.GetLogIndex(), LogID: hex.EncodeToString(entry.GetLogId().GetKeyId())}
	legacy.Rekor.SignedEntryTimestamp = entry.GetInclusionPromise().GetSignedEntryTimestamp()
	var record codexRekorInclusion
	record.codexRekorPayload = legacy.Rekor.Payload
	proof := entry.GetInclusionProof()
	record.Verification.InclusionProof.LogIndex = proof.GetLogIndex()
	record.Verification.InclusionProof.TreeSize = proof.GetTreeSize()
	record.Verification.InclusionProof.RootHash = hex.EncodeToString(proof.GetRootHash())
	record.Verification.InclusionProof.Checkpoint = proof.GetCheckpoint().GetEnvelope()
	for _, v := range proof.GetHashes() {
		record.Verification.InclusionProof.Hashes = append(record.Verification.InclusionProof.Hashes, hex.EncodeToString(v))
	}
	legacyJSON := chk(json.Marshal(legacy))
	proofJSON := chk(json.Marshal(map[string]codexRekorInclusion{"fixture": record}))
	index, err := CodexReleaseLogIndex(legacyJSON)
	if err != nil || index != entry.GetLogIndex() {
		t.Fatalf("release log index = %d, %v", index, err)
	}
	for _, tc := range []struct {
		name, release         string
		artifact, rekorRecord []byte
		wantVerified          bool
	}{
		{"verified release", release, artifact, proofJSON, true},
		{"different tag", "0.178.1", artifact, proofJSON, false},
		{"different artifact", release, []byte("changed bytes"), proofJSON, false},
		{"missing inclusion proof", release, artifact, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyCodexRelease(f.material(t), tc.release, sha256.Sum256(tc.artifact), bytes.NewReader(tc.artifact), legacyJSON, tc.rekorRecord)
			if tc.wantVerified != (err == nil) {
				t.Fatalf("verified = %t, error %v", err == nil, err)
			}
		})
	}
}
