package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
)

// RC1 release gate, finding 6: restore names the schema of the archive and the
// schema of the installed minion separately, instead of printing the archive's
// schema as if it were the installed one.
func TestRunHubRestorePrintsArchiveAndInstalledSchema(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	archive := filepath.Join(t.TempDir(), "hub.tar.gz")
	if err := runHubBackup(ctx, &bytes.Buffer{}, hubBackupDeps{}, src, archive, plainBackup); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "restored")
	hostOnly := hubBackupDeps{containerDir: func(string) containerKind { return notContainer }}
	var out bytes.Buffer
	if err := runHubRestore(ctx, &out, hostOnly, dst, archive, false, "", 0); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`archive schema (\d+), written by minion [^;]+; installed schema (\d+)`).FindStringSubmatch(out.String())
	if m == nil {
		t.Fatalf("output does not label both schemas: %q", out.String())
	}
	archived, _ := strconv.Atoi(m[1])
	installed, _ := strconv.Atoi(m[2])
	// The archive was written by this very build: both are the newest schema.
	if archived <= 0 || installed != archived {
		t.Errorf("archive schema %d, installed schema %d", archived, installed)
	}
}

// legacySchema20Archive writes a format-1 (0.6.x) archive whose database is
// migrated only up to schema 20, from the migration files of the Hub store.
func legacySchema20Archive(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	migDir := filepath.Join("..", "hub", "store", "migrations")
	ents, err := os.ReadDir(migDir)
	if err != nil {
		t.Fatal(err)
	}
	mig := fstest.MapFS{}
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".sql") || e.Name() >= "0021" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(migDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		mig["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
	}
	dir := filepath.Join(t.TempDir(), "old")
	s, err := store.Open(dir, store.WithMigrations(mig, "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(t.TempDir(), "snap.db")
	if _, err := s.DB().ExecContext(ctx, `VACUUM INTO ?`, snap); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	bodies := map[string][]byte{}
	for name, path := range map[string]string{store.DBFile: snap, store.DataKeyFile: filepath.Join(dir, store.DataKeyFile)} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		bodies[name] = b
	}
	m := store.Manifest{Format: 1, Version: "0.6.3", SchemaVersion: 20, CreatedAt: "2026-01-01T00:00:00Z"}
	names := []string{store.DataKeyFile, store.DBFile}
	for _, name := range names {
		sum := sha256.Sum256(bodies[name])
		m.Files = append(m.Files, store.ManifestEntry{Name: name, Size: int64(len(bodies[name])), SHA256: hex.EncodeToString(sum[:])})
	}
	mb, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write := func(name string, body []byte) {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o600, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	write(store.ManifestFile, mb)
	for _, name := range names {
		write(name, bodies[name])
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "legacy.tar.gz")
	if err := os.WriteFile(archive, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return archive
}

// RC2 release gate (H6 test gap): an archive of an older schema shows its own
// schema (20) and the installed one (24 or later) separately.
func TestRunHubRestoreOfAnOlderSchemaArchiveShowsBothSchemas(t *testing.T) {
	archive := legacySchema20Archive(t)
	dst := filepath.Join(t.TempDir(), "restored")
	hostOnly := hubBackupDeps{containerDir: func(string) containerKind { return notContainer }}
	var out bytes.Buffer
	if err := runHubRestore(context.Background(), &out, hostOnly, dst, archive, false, "", 0); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`archive schema (\d+), written by minion [^;]+; installed schema (\d+)`).FindStringSubmatch(out.String())
	if m == nil || m[1] != "20" {
		t.Fatalf("want archive schema 20 and the installed schema in %q", out.String())
	}
	if n, err := strconv.Atoi(m[2]); err != nil || n < 24 {
		t.Fatalf("installed schema %q, want 24 or later", m[2])
	}
}

// migrationsBelow returns the Hub migrations whose file names sort before
// below, as an fs for store.WithMigrations.
func migrationsBelow(t *testing.T, below string) fstest.MapFS {
	t.Helper()
	migDir := filepath.Join("..", "hub", "store", "migrations")
	ents, err := os.ReadDir(migDir)
	if err != nil {
		t.Fatal(err)
	}
	mig := fstest.MapFS{}
	for _, e := range ents {
		if !strings.HasSuffix(e.Name(), ".sql") || e.Name() >= below {
			continue
		}
		b, err := os.ReadFile(filepath.Join(migDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		mig["migrations/"+e.Name()] = &fstest.MapFile{Data: b}
	}
	return mig
}

// Migration 0046 (invitation codes): an archive of the schema before it
// (v0.26.0) restores, and the restored Hub gains the table at its next start.
func TestRunHubRestoreOfASchema45ArchiveGainsInvitationCodes(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src, store.WithMigrations(migrationsBelow(t, "0046"), "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	archive := filepath.Join(t.TempDir(), "hub.tar.gz")
	if err := runHubBackup(ctx, &bytes.Buffer{}, hubBackupDeps{}, src, archive, plainBackup); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "restored")
	hostOnly := hubBackupDeps{containerDir: func(string) containerKind { return notContainer }}
	var out bytes.Buffer
	if err := runHubRestore(ctx, &out, hostOnly, dst, archive, false, "", 0); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`archive schema (\d+), written by minion [^;]+; installed schema (\d+)`).FindStringSubmatch(out.String())
	if m == nil || m[1] != "45" {
		t.Fatalf("want archive schema 45 in %q", out.String())
	}
	if n, err := strconv.Atoi(m[2]); err != nil || n < 46 {
		t.Fatalf("installed schema %q, want 46 or later", m[2])
	}
	r, err := store.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if list, err := r.ListInvitationCodes(ctx, ""); err != nil || len(list) != 0 {
		t.Fatalf("invitation codes after the restore = %+v, %v", list, err)
	}
}

// Migration 0047 (policy revision of the access map): an archive of the
// schema before it restores, and the restored Hub starts the revision at 1;
// an archive of a later schema carries the revision it had.
func TestRunHubRestoreOfASchema46ArchiveGainsThePolicyRevision(t *testing.T) {
	ctx := context.Background()
	hostOnly := hubBackupDeps{containerDir: func(string) containerKind { return notContainer }}
	restore := func(src string) (*store.Store, string) {
		t.Helper()
		archive := filepath.Join(t.TempDir(), "hub.tar.gz")
		if err := runHubBackup(ctx, &bytes.Buffer{}, hubBackupDeps{}, src, archive, plainBackup); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(t.TempDir(), "restored")
		var out bytes.Buffer
		if err := runHubRestore(ctx, &out, hostOnly, dst, archive, false, "", 0); err != nil {
			t.Fatal(err)
		}
		r, err := store.Open(dst)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		return r, out.String()
	}

	old := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(old, store.WithMigrations(migrationsBelow(t, "0047"), "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	r, out := restore(old)
	if m := regexp.MustCompile(`archive schema (\d+),`).FindStringSubmatch(out); m == nil || m[1] != "46" {
		t.Fatalf("want archive schema 46 in %q", out)
	}
	if v, err := r.PolicyRevision(ctx); err != nil || v != 1 {
		t.Fatalf("policy revision after the restore = %d, %v; want 1", v, err)
	}

	cur := filepath.Join(t.TempDir(), "hub")
	s, err = store.Open(cur)
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if _, err := s.NextPolicyRevision(ctx); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.Close()
	r, _ = restore(cur)
	if v, err := r.PolicyRevision(ctx); err != nil || v != 5 {
		t.Fatalf("policy revision after the restore = %d, %v; want 5", v, err)
	}
}

// Migration 0046 (invitation codes): a code survives a backup and a restore,
// and its sealed value opens with the restored data key.
func TestRunHubRestoreCarriesInvitationCodes(t *testing.T) {
	ctx := context.Background()
	key, err := identity.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.SaveKey(filepath.Join(src, store.IdentityKeyFile), key); err != nil {
		t.Fatal(err)
	}
	if err := s.PutHubIdentity(ctx, store.HubIdentityRow{Pub: key.Public(), Fingerprint: key.Fingerprint().String(), CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	code := identity.NewPairingCode()
	row := store.InvitationCodeRow{
		ID: store.NewID(), PairingID: code.PairingID(), CreatorID: "u1", Label: "lab", RootID: key.Fingerprint().String(),
		CreatedAt: 1000, ExpiresAt: 2000,
	}
	if err := s.InsertInvitationCode(ctx, row, code); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	archive := filepath.Join(t.TempDir(), "hub.tar.gz")
	if err := runHubBackup(ctx, &bytes.Buffer{}, hubBackupDeps{}, src, archive, plainBackup); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "restored")
	hostOnly := hubBackupDeps{containerDir: func(string) containerKind { return notContainer }}
	if err := runHubRestore(ctx, &bytes.Buffer{}, hostOnly, dst, archive, false, "", 0); err != nil {
		t.Fatal(err)
	}
	r, err := store.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	got, err := r.InvitationCodeByID(ctx, row.ID)
	if err != nil || got.PairingID != row.PairingID || got.Label != "lab" || got.RootID != row.RootID || got.ExpiresAt != 2000 || !got.Sealed {
		t.Fatalf("restored row = %+v, %v", got, err)
	}
	open, err := r.InvitationCodeSecret(ctx, row.ID)
	if err != nil || open.Canonical() != code.Canonical() {
		t.Fatalf("restored code: %v", err)
	}
}
