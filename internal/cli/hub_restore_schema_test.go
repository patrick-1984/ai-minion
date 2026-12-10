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
	"time"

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

// Migration 0047 (registration requests): an archive of the schema before it
// (v0.27.0) restores, and the restored Hub gains the tables at its next start.
func TestRunHubRestoreOfASchema46ArchiveGainsRegistrationRequests(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src, store.WithMigrations(migrationsBelow(t, "0047"), "migrations"))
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
	if m == nil || m[1] != "46" {
		t.Fatalf("want archive schema 46 in %q", out.String())
	}
	if n, err := strconv.Atoi(m[2]); err != nil || n < 47 {
		t.Fatalf("installed schema %q, want 47 or later", m[2])
	}
	r, err := store.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if list, err := r.ListRegistrationRequests(ctx, ""); err != nil || len(list) != 0 {
		t.Fatalf("registration requests after the restore = %+v, %v", list, err)
	}
	if list, err := r.ListRegistrationDomains(ctx); err != nil || len(list) != 0 {
		t.Fatalf("registration domains after the restore = %+v, %v", list, err)
	}
}

// Migration 0047 (registration requests): a request and a domain list
// survive a backup and a restore.
func TestRunHubRestoreCarriesRegistrationRequests(t *testing.T) {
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
	row := store.RegistrationRequestRow{
		ID: store.NewID(), WorkerPub: bytes.Repeat([]byte{1}, 32), Name: "build-box", RootID: key.Fingerprint().String(),
		Nonce: bytes.Repeat([]byte{2}, store.RegistrationNonceSize), ProviderID: "default", Issuer: "https://idp.example",
		Subject: "alice", Email: "alice@example.com", Origin: store.RegistrationOriginClient,
		SignInMethod: store.RegistrationSignInDevice, State: store.RegistrationAwaitingApproval, CreatedAt: 1000, ExpiresAt: 2000,
	}
	if err := s.InsertRegistrationRequest(ctx, store.InsertRegistrationParams{Row: row, MaxOpenPerIdentity: 5}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRegistrationDomains(ctx, store.PutRegistrationDomainsParams{ProviderID: "default", Domains: []string{"example.com"}}); err != nil {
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
	got, err := r.RegistrationRequestByID(ctx, row.ID)
	if err != nil || got.State != store.RegistrationAwaitingApproval || got.Subject != "alice" || !bytes.Equal(got.WorkerPub, row.WorkerPub) {
		t.Fatalf("restored request = %+v, %v", got, err)
	}
	if d, err := r.RegistrationDomains(ctx, "default"); err != nil || len(d) != 1 || d[0] != "example.com" {
		t.Fatalf("restored domains = %v, %v", d, err)
	}
}

// Migration 0048 (origin of API keys): an archive of the schema before it
// (v0.28.0) restores, and the restored Hub gains the columns at its next
// start.
func TestRunHubRestoreOfASchema47ArchiveGainsLoginKeyColumns(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src, store.WithMigrations(migrationsBelow(t, "0048"), "migrations"))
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
	if m == nil || m[1] != "47" {
		t.Fatalf("want archive schema 47 in %q", out.String())
	}
	if n, err := strconv.Atoi(m[2]); err != nil || n < 48 {
		t.Fatalf("installed schema %q, want 48 or later", m[2])
	}
	r, err := store.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if list, err := r.ListAPIKeys(ctx, ""); err != nil || len(list) != 0 {
		t.Fatalf("API keys after the restore = %+v, %v", list, err)
	}
}

// Migration 0048 (origin of API keys): a login key survives a backup and a
// restore with its origin and device label.
func TestRunHubRestoreCarriesLoginKeys(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	owner := store.NewID()
	if _, err := s.SeedAdmin(ctx, store.SeedAdminParams{User: store.UserRow{ID: owner, Username: "alice", Active: true}, Marker: "admin_seed"}); err != nil {
		t.Fatal(err)
	}
	key := store.APIKeyRow{
		ID: store.NewID(), OwnerID: owner, Name: "laptop", Hash: bytes.Repeat([]byte{7}, 32), Hint: "abcdefgh",
		Actions: []string{"read"}, CreatedAt: 1000, Scopes: []store.APIKeyScopeRow{{Kind: "everything"}},
		Origin: store.APIKeyOriginLogin, DeviceLabel: "laptop",
	}
	if err := s.CreateAPIKey(ctx, key, nil); err != nil {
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
	got, err := r.APIKeyByID(ctx, key.ID)
	if err != nil || got.Origin != store.APIKeyOriginLogin || got.DeviceLabel != "laptop" || got.ExpiresAt != 0 {
		t.Fatalf("restored key = %+v, %v", got, err)
	}
}

// Migration 0049 (retirement of the pairing code, epic E6): an archive of the
// schema before it (v0.29.0) restores, and at its next start the restored Hub
// has no pairing tables and no reusable key a person created.
func TestRunHubRestoreOfASchema48ArchiveRetiresPairing(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src, store.WithMigrations(migrationsBelow(t, "0049"), "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO invitation_keys (id, secret_hash, mode, kind, ttl, creator_id, created_at)
		VALUES ('k-reusable', randomblob(32), 'reusable', 'private', 'unlimited', 'u1', 1)`); err != nil {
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
	if m == nil || m[1] != "48" {
		t.Fatalf("want archive schema 48 in %q", out.String())
	}
	if n, err := strconv.Atoi(m[2]); err != nil || n < 49 {
		t.Fatalf("installed schema %q, want 49 or later", m[2])
	}
	r, err := store.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var revoked bool
	if err := r.DB().QueryRowContext(ctx, `SELECT revoked FROM invitation_keys WHERE id = 'k-reusable'`).Scan(&revoked); err != nil || !revoked {
		t.Fatalf("the reusable key after the restore: revoked %v, %v", revoked, err)
	}
	var tables int
	if err := r.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('pending_pairings', 'used_pairing_codes')`).Scan(&tables); err != nil || tables != 0 {
		t.Fatalf("pairing tables after the restore: %d, %v", tables, err)
	}
}

// The Hub migration of the automatic removal (epic E9; 0050,
// found by its name): an archive of the schema before it restores, and the
// restored Hub's Workers start with the time of the migration, as does the
// Hub value last_alive_at.
func TestRunHubRestoreOfAnArchiveBeforeLastSeenGainsIt(t *testing.T) {
	ctx := context.Background()
	names, err := filepath.Glob(filepath.Join("..", "hub", "store", "migrations", "*_worker_last_seen.sql"))
	if err != nil || len(names) != 1 {
		t.Fatalf("migration *_worker_last_seen.sql: %v, %v", names, err)
	}
	prefix := filepath.Base(names[0])[:4]
	src := filepath.Join(t.TempDir(), "hub")
	s, err := store.Open(src, store.WithMigrations(migrationsBelow(t, prefix), "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	pub := bytes.Repeat([]byte{7}, 32)
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO workers (id, worker_pub, name, owner_id, kind, created_at) VALUES ('w1', ?, 'pi', 'u1', 'private', 1000)`, pub); err != nil {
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
	before := time.Now().Truncate(time.Second).UnixMilli()
	if err := runHubRestore(ctx, &out, hostOnly, dst, archive, false, "", 0); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`archive schema (\d+), written by minion [^;]+; installed schema (\d+)`).FindStringSubmatch(out.String())
	want, _ := strconv.Atoi(prefix)
	if m == nil || m[1] != strconv.Itoa(want-1) {
		t.Fatalf("want archive schema %d in %q", want-1, out.String())
	}
	r, err := store.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	after := time.Now().UnixMilli()
	var seen int64
	if err := r.DB().QueryRowContext(ctx, `SELECT last_seen_at FROM workers WHERE id = 'w1'`).Scan(&seen); err != nil || seen < before || seen > after {
		t.Fatalf("restored last_seen_at = %d, %v; want the time of the migration (%d to %d)", seen, err, before, after)
	}
	var alive string
	if err := r.DB().QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, store.LastAliveAtKey).Scan(&alive); err != nil {
		t.Fatal(err)
	}
	if n, err := strconv.ParseInt(alive, 10, 64); err != nil || n < before || n > after {
		t.Fatalf("restored last_alive_at = %q, %v", alive, err)
	}
}

// Migration 0051 (policy revision of the access map): an archive of the
// schema before it restores, and the restored Hub starts the revision at 1;
// an archive of a later schema carries the revision it had.
func TestRunHubRestoreOfASchema50ArchiveGainsThePolicyRevision(t *testing.T) {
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
	s, err := store.Open(old, store.WithMigrations(migrationsBelow(t, "0051"), "migrations"))
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	r, out := restore(old)
	if m := regexp.MustCompile(`archive schema (\d+),`).FindStringSubmatch(out); m == nil || m[1] != "50" {
		t.Fatalf("want archive schema 50 in %q", out)
	}
	// Migration 0051 starts the counter at 1; the conversion to the one
	// access model at the end of the restore (v0.34.0) raises it once.
	if v, err := r.PolicyRevision(ctx); err != nil || v != 2 {
		t.Fatalf("policy revision after the restore = %d, %v; want 2", v, err)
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
	if v, err := r.PolicyRevision(ctx); err != nil || v != 6 {
		t.Fatalf("policy revision after the restore = %d, %v; want 6 (5 and the conversion)", v, err)
	}
}
