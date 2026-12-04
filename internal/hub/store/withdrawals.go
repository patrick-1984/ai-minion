package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

// The withdrawal list (epic E7): the file withdrawals.log in the data
// directory, beside the database. Every final withdrawal adds one line to it,
// and syncs the file, before its database transaction commits; a line that
// cannot be written fails the withdrawal. A line holds no secret, only the
// kind, the id of the object, the Worker key of a removal, the count of uses
// of a used code or one-time key, and the time. The file is private to the
// user that runs the Hub, like the database.
//
// The backup archive does not contain the file and a restore never replaces
// it, so a database restored from an older copy meets the present list.

// WithdrawalsFile is the withdrawal list in the data directory.
const WithdrawalsFile = "withdrawals.log"

// Kinds of a line of the withdrawal list.
const (
	// WithdrawalWorkerRemoved is a removed Worker: its id and its key
	// (WorkerPub). Every tombstone writes one.
	WithdrawalWorkerRemoved = "worker_removed"
	// WithdrawalAPIKeyRevoked is a revoked API key.
	WithdrawalAPIKeyRevoked = "api_key_revoked"
	// WithdrawalGrantRevoked is a revoked session grant.
	WithdrawalGrantRevoked = "grant_revoked"
	// WithdrawalInvitationKeyRevoked is a revoked invitation key.
	WithdrawalInvitationKeyRevoked = "invitation_key_revoked"
	// WithdrawalInvitationCodeRevoked is a revoked invitation code.
	WithdrawalInvitationCodeRevoked = "invitation_code_revoked"
	// WithdrawalInvitationKeyUsed is a use of a one-time invitation key, with
	// the count of its uses after it (Uses).
	WithdrawalInvitationKeyUsed = "invitation_key_used"
	// WithdrawalInvitationCodeUsed is a use of an invitation code, with the
	// count of its uses after it (Uses).
	WithdrawalInvitationCodeUsed = "invitation_code_used"
)

// Withdrawal is one line of the withdrawal list.
type Withdrawal struct {
	Kind string `json:"kind"`
	// ID is the id of the Worker, API key, grant, invitation key or code.
	ID string `json:"id"`
	// WorkerPub is the public key of a removed Worker.
	WorkerPub []byte `json:"worker_pub,omitempty"`
	// Uses is the count of uses of a used code or one-time key.
	Uses int `json:"uses,omitempty"`
	// At is the time of the withdrawal.
	At ops.Timestamp `json:"at"`
}

// withdrawalAt converts unix milliseconds to the time of a line.
func withdrawalAt(ms int64) ops.Timestamp { return ops.Timestamp(FromUnixMS(ms)) }

// appendWithdrawals appends one line per withdrawal to the list and syncs
// the file. The caller runs it inside the transaction of the withdrawals,
// after their database change, so that an error rolls the change back.
func (s *Store) appendWithdrawals(ws ...Withdrawal) error {
	if len(ws) == 0 {
		return nil
	}
	var buf []byte
	for _, w := range ws {
		line, err := json.Marshal(w)
		if err != nil {
			return fmt.Errorf("store: write the withdrawal list: %w", err)
		}
		buf = append(append(buf, line...), '\n')
	}
	s.withdrawMu.Lock()
	defer s.withdrawMu.Unlock()
	if err := appendWithdrawalLines(filepath.Join(s.dir, WithdrawalsFile), buf); err != nil {
		return fmt.Errorf("store: write the withdrawal list: %w", err)
	}
	return nil
}

// appendWithdrawalLines appends buf to the list at p, creating it private
// when it does not exist. A last line without its line end (a write that
// failed half way, whose withdrawal did not commit) is ended first, so that
// it never swallows the next line.
func appendWithdrawalLines(p string, buf []byte) (err error) {
	f, err := os.OpenFile(p, os.O_RDWR|os.O_APPEND, 0)
	if errors.Is(err, os.ErrNotExist) {
		nf, cerr := createPrivate(p)
		switch {
		case cerr == nil:
			if err := nf.Close(); err != nil {
				return err
			}
			syncWithdrawalsDir(filepath.Dir(p))
		case !errors.Is(cerr, os.ErrExist):
			return cerr
		}
		f, err = os.OpenFile(p, os.O_RDWR|os.O_APPEND, 0)
	}
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if n := st.Size(); n > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], n-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			buf = append([]byte{'\n'}, buf...)
		}
	}
	if _, err := f.Write(buf); err != nil {
		return err
	}
	return f.Sync()
}

// syncWithdrawalsDir makes the entry of a new list durable. Best effort: a
// file system that cannot sync a directory still keeps the file.
func syncWithdrawalsDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// ReadWithdrawals reads the withdrawal list of the data directory dir, in
// the order it was written. A missing list has no lines. A line that cannot
// be read (a write that failed half way, whose withdrawal did not commit) is
// skipped.
func ReadWithdrawals(dir string) ([]Withdrawal, error) {
	b, err := os.ReadFile(filepath.Join(dir, WithdrawalsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: read the withdrawal list: %w", err)
	}
	var out []Withdrawal
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var w Withdrawal
		if err := json.Unmarshal(line, &w); err != nil || w.Kind == "" || w.ID == "" {
			continue
		}
		out = append(out, w)
	}
	return out, nil
}
