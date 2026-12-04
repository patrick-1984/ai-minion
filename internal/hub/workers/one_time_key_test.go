package workers

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/hub/store"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// TestOneTimeKeyService: with the build switch of epic E1 on, the key service
// makes one-time keys only, for small devices that cannot use codes (Q1). A
// one-time key enrols a client without enroll.code through enroll_invite and
// is refused for a hello that announces enroll.code; the infrastructure key
// file enrols both; a reusable key cannot be made; no operation of the
// catalog makes a key.
func TestOneTimeKeyService(t *testing.T) {
	var infraKey identity.InviteKey
	path := filepath.Join(t.TempDir(), "infra.key")
	h := newEnrollHub(t, func(c *EnrollConfig) {
		k, err := identity.NewInviteKey(c.HubFingerprint)
		if err != nil {
			t.Fatal(err)
		}
		infraKey = k
		if err := os.WriteFile(path, []byte(k.String()+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if c.Infra, err = LoadInfraKey(path, c.HubFingerprint); err != nil {
			t.Fatal(err)
		}
	})
	if h.inv.codesOn != proto.EnrollCodeEnabled || h.enr.codesOn != proto.EnrollCodeEnabled {
		t.Fatalf("the services do not follow the build switch %v", proto.EnrollCodeEnabled)
	}
	h.inv.codesOn, h.enr.codesOn = true, true
	ctx := context.Background()
	admin := seedUser(t, h.st, "root", true)
	user := seedUser(t, h.st, "ines", false)
	codes := []string{proto.FeatureEnrollCode}

	// A reusable key cannot be made, by a user or by an admin.
	for _, c := range []InvitationCaller{{UserID: user, Actor: user}, {UserID: admin, Actor: admin, Admin: true}} {
		_, err := h.inv.Create(ctx, c, ops.InvitationCreateArgs{Mode: ops.InvitationReusable, TTL: ops.TTL1h})
		if codeOf(err) != proto.CodeInvalidArgument || !strings.Contains(err.Error(), "invitation code") {
			t.Errorf("reusable key for admin=%v: %v", c.Admin, err)
		}
	}
	if list, err := h.inv.List(ctx, InvitationCaller{UserID: admin, Actor: admin, Admin: true}, true); err != nil ||
		len(list.Invitations) != 1 || list.Invitations[0].Source != store.InvitationSourceInfraFile {
		t.Fatalf("a refused key was stored: %+v err=%v", list, err)
	}

	// A one-time key is made and enrols a client without enroll.code.
	small := h.create(user, false, ops.InvitationCreateArgs{Mode: ops.InvitationOneTime, TTL: ops.TTL1h})
	if small.Mode != ops.InvitationOneTime || !strings.HasPrefix(small.Key, "mnk_") {
		t.Fatalf("one-time key = %+v", small)
	}
	w := h.enroll(newKey(t), "esp32", secretFrame(secretOf(t, small.Key))).welcome(t)
	if row, err := h.st.WorkerByID(ctx, w.WorkerID); err != nil || row.OwnerID != user || row.Kind != store.WorkerKindPrivate || !row.Pending {
		t.Fatalf("worker = %+v err=%v", row, err)
	}

	// The same kind of key is refused for a hello with enroll.code and
	// consumes nothing; a small device still enrols with it afterwards.
	other := h.create(user, false, ops.InvitationCreateArgs{Mode: ops.InvitationOneTime, TTL: ops.TTL1h})
	a := h.enrollAnnouncing(newKey(t), "linux", codes, secretFrame(secretOf(t, other.Key)))
	if a.code() != proto.CodeInviteInvalid || !strings.Contains(string(a.body), "use an invitation code") {
		t.Fatalf("a client with enroll.code got %s", a.body)
	}
	if n := h.uses(other.ID); n != 0 {
		t.Errorf("the refused key has %d uses, want 0", n)
	}
	h.enroll(newKey(t), "openwrt", secretFrame(secretOf(t, other.Key))).welcome(t)

	// The infrastructure key file enrols both.
	secret := secretOf(t, infraKey.String())
	for _, features := range [][]string{nil, codes} {
		w := h.enrollAnnouncing(newKey(t), "edge", features, secretFrame(secret)).welcome(t)
		if row, err := h.st.WorkerByID(ctx, w.WorkerID); err != nil || row.Kind != store.WorkerKindInfrastructure {
			t.Errorf("infrastructure key with features %v: %+v err=%v", features, row, err)
		}
	}

	// No operation of the catalog makes a key: with the switch on, the
	// invitation operations are the code forms.
	catalog := map[string]ops.Op{}
	for _, op := range ops.All() {
		catalog[op.Name] = op
	}
	for _, op := range append(ops.InvitationCodeOps(), ops.WorkerEnrollmentReissueOp()) {
		catalog[op.Name] = op
	}
	for name, op := range catalog {
		if op.Result == reflect.TypeFor[ops.InvitationCreateResult]() {
			t.Errorf("%s makes an invitation key", name)
		}
	}
}
