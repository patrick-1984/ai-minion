package diag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// AndroidStatusPath is where the Android app writes its device status
// (contract C2), relative to the state directory, by a temporary file and a
// rename.
const AndroidStatusPath = "device/android-status.json"

// DefaultStatusPoll is how often the [Watcher] looks at the status file.
const DefaultStatusPoll = 2 * time.Second

// ReadAndroidStatus reads the app's device status: a JSON object of at most
// proto.MaxAndroidStatus bytes, compacted. A missing file is (nil, nil).
func ReadAndroidStatus(stateDir string) (json.RawMessage, error) {
	f, err := os.Open(filepath.Join(stateDir, AndroidStatusPath))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, proto.MaxAndroidStatus+1))
	if err != nil {
		return nil, err
	}
	return CleanStatus(b)
}

// CleanStatus checks and compacts a device status document: a JSON object
// within proto.MaxAndroidStatus bytes.
func CleanStatus(b []byte) (json.RawMessage, error) {
	if len(b) > proto.MaxAndroidStatus {
		return nil, fmt.Errorf("diag: the device status is larger than %d bytes", proto.MaxAndroidStatus)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(b, &obj); err != nil || obj == nil {
		return nil, errors.New("diag: the device status is not a JSON object")
	}
	var out bytes.Buffer
	if err := json.Compact(&out, b); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Watcher follows the app's device status file and tells its subscribers
// about every change.
type Watcher struct {
	stateDir string
	interval time.Duration

	mu   sync.Mutex
	cur  json.RawMessage
	subs []func(json.RawMessage)
}

// NewWatcher returns a watcher of the state directory's status file; it reads
// the file once now. interval 0 means DefaultStatusPoll.
func NewWatcher(stateDir string, interval time.Duration) *Watcher {
	if interval <= 0 {
		interval = DefaultStatusPoll
	}
	w := &Watcher{stateDir: stateDir, interval: interval}
	w.Poll()
	return w
}

// Current is the last valid status read; nil when there is none.
func (w *Watcher) Current() json.RawMessage {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.cur)
}

// OnChange registers fn for every change of the status.
func (w *Watcher) OnChange(fn func(json.RawMessage)) {
	if fn == nil {
		return
	}
	w.mu.Lock()
	w.subs = append(w.subs, fn)
	w.mu.Unlock()
}

// Poll reads the file once and reports whether the status changed. An
// unreadable or invalid file keeps the last valid status (a write in
// progress); a removed file clears it.
func (w *Watcher) Poll() bool {
	st, err := ReadAndroidStatus(w.stateDir)
	if err != nil {
		return false
	}
	w.mu.Lock()
	if bytes.Equal(st, w.cur) {
		w.mu.Unlock()
		return false
	}
	w.cur = st
	subs := slices.Clone(w.subs)
	w.mu.Unlock()
	for _, fn := range subs {
		fn(slices.Clone(st))
	}
	return true
}

// Run polls until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(w.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.Poll()
		}
	}
}
