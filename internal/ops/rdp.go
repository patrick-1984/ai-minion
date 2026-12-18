package ops

import (
	"encoding/hex"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Desktop operations are answered by the Hub. Only the owner's signed-in
// browser can change RDP connections, certificates or delegations.
const (
	OpRDPManage        = "rdp_manage"
	OpRDPList          = "rdp_list"
	OpRDPObserve       = "rdp_observe"
	OpRDPInput         = "rdp_input"
	OpRDPClipboardGet  = "rdp_clipboard_get"
	OpRDPClipboardSet  = "rdp_clipboard_set"
	OpRDPClipboardCopy = "rdp_clipboard_copy"

	RDPMaxClipboardBytes = 128 << 10
	RDPMaxTextBytes      = 16 << 10
	RDPMaxImageBytes     = 450 << 10
)

// RDPClientOp is a closed list. A future management operation can never
// accidentally become a Worker call or a tool by prefix matching.
func RDPClientOp(op string) bool {
	switch op {
	case OpRDPList, OpRDPObserve, OpRDPInput, OpRDPClipboardGet, OpRDPClipboardSet, OpRDPClipboardCopy:
		return true
	}
	return false
}

type RDPManageArgs struct {
	Action      string `json:"action"`
	Address     string `json:"address,omitempty"`
	Username    string `json:"username,omitempty"`
	Domain      string `json:"domain,omitempty"`
	Password    string `json:"password,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Challenge   string `json:"challenge,omitempty"`
	DesktopID   string `json:"desktop_id,omitempty"`
	WorkerID    string `json:"worker_id,omitempty"`
	Access      string `json:"access,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	Confirm     bool   `json:"confirm,omitempty"`
	Clipboard   bool   `json:"clipboard,omitempty"`
	// DesktopWorkerID names a saved desktop (a Hub-hosted desktop Worker)
	// for inspect, connect, pause, delete and grant.
	DesktopWorkerID string `json:"desktop_worker_id,omitempty"`
	// SaveKey is the opaque idempotency key of a save: a UUIDv7 the
	// browser chooses once per Save as Worker. A repeated save with the same
	// key returns the same desktop Worker.
	SaveKey string `json:"save_key,omitempty"`
	// ClipboardRead and ClipboardWrite are the separate clipboard choices of
	// a desktop grant. Both default off; write needs control.
	ClipboardRead  bool `json:"clipboard_read,omitempty"`
	ClipboardWrite bool `json:"clipboard_write,omitempty"`
	// WorkerEpoch is the enrollment generation of the Worker the owner
	// chose (rdp_list sources): a grant to a Worker reassigned, re-keyed
	// or disabled since is refused.
	WorkerEpoch *int64 `json:"worker_epoch,omitempty"`
}

type RDPManageResult struct {
	State   string      `json:"state"`
	Peer    *RDPPeer    `json:"peer,omitempty"`
	Desktop *RDPDesktop `json:"desktop,omitempty"`
	// Saved is the saved desktop Worker a save, pause or grant changed.
	Saved *RDPSavedDesktop `json:"saved,omitempty"`
}

// Desktop Worker readiness: the live lease is up (online), the owner
// disconnected it (offline), it needs the owner's browser sign-in
// (sign_in_needed, also after every Hub restart), its certificate needs a
// review (review_certificate), or the last attempt could not reach it
// (unreachable).
const (
	RDPDesktopOnline            = "online"
	RDPDesktopOffline           = "offline"
	RDPDesktopSignInNeeded      = "sign_in_needed"
	RDPDesktopReviewCertificate = "review_certificate"
	RDPDesktopUnreachable       = "unreachable"
)

// RDPSavedDesktop is a saved desktop as its owner sees it. It holds no
// password: the owner signs in from the browser.
type RDPSavedDesktop struct {
	WorkerID   string `json:"worker_id"`
	WorkerName string `json:"worker_name"`
	Address    string `json:"address"`
	Username   string `json:"username"`
	Domain     string `json:"domain,omitempty"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	State      string `json:"state"`
	// DesktopID is the live desktop of this Worker while it is online.
	DesktopID string            `json:"desktop_id,omitempty"`
	Grants    []RDPDesktopGrant `json:"grants,omitempty"`
}

// RDPDesktopGrant is one Worker's durable access to a saved desktop. It
// covers the authorized local callers of that Worker. Current is false once
// the Worker's enrollment changed (reassigned, re-keyed or disabled).
type RDPDesktopGrant struct {
	WorkerID       string `json:"worker_id"`
	Access         string `json:"access"`
	ClipboardRead  bool   `json:"clipboard_read,omitempty"`
	ClipboardWrite bool   `json:"clipboard_write,omitempty"`
	Current        bool   `json:"current"`
}

// The certificate and desktop times are UTC Unix milliseconds.
type RDPPeer struct {
	NameMismatch bool   `json:"name_mismatch,omitempty"`
	SelfSigned   bool   `json:"self_signed,omitempty"`
	Address      string `json:"address"`
	Subject      string `json:"subject,omitempty"`
	Issuer       string `json:"issuer,omitempty"`
	Fingerprint  string `json:"fingerprint"`
	Previous     string `json:"previous,omitempty"`
	Problem      string `json:"problem,omitempty"`
	Security     string `json:"security,omitempty"`
	Challenge    string `json:"challenge,omitempty"`
	NotBefore    int64  `json:"not_before,omitempty"`
	NotAfter     int64  `json:"not_after,omitempty"`
	Verified     bool   `json:"verified"`
	Pinned       bool   `json:"pinned"`
}

type RDPListArgs struct{}
type RDPListResult struct {
	Desktops   []RDPDesktop `json:"desktops"`
	Trusted    []RDPPeer    `json:"trusted,omitempty"`
	CanConnect bool         `json:"can_connect"`
	// Saved are the owner's saved desktop Workers (owner browser only).
	Saved []RDPSavedDesktop `json:"saved,omitempty"`
	// Sources are the Workers that can receive desktop access now, with
	// their enrollment generation (owner browser only).
	Sources []RDPSourceWorker `json:"sources,omitempty"`
}

// RDPSourceWorker is a Worker that can receive desktop access and its
// current enrollment generation, which a grant names.
type RDPSourceWorker struct {
	WorkerID string `json:"worker_id"`
	Epoch    int64  `json:"epoch"`
}

type RDPDesktop struct {
	DesktopID     string     `json:"desktop_id"`
	Address       string     `json:"address"`
	Security      string     `json:"security"`
	Layout        int64      `json:"layout"`
	Revision      int64      `json:"revision"`
	Width         int        `json:"width"`
	Height        int        `json:"height"`
	Authenticated bool       `json:"authenticated"`
	Clipboard     bool       `json:"clipboard"`
	CanControl    bool       `json:"can_control"`
	CanClipboard  bool       `json:"can_clipboard"`
	Owner         bool       `json:"owner"`
	Shares        []RDPShare `json:"shares,omitempty"`
	ConnectedAt   int64      `json:"connected_at"`
	// WorkerID and WorkerName name the saved desktop Worker this live
	// desktop belongs to; absent for a desktop that was not saved. Agents
	// find the current desktop_id of a saved desktop by them: desktop_id
	// changes on every sign-in, the Worker does not.
	WorkerID   string `json:"worker_id,omitempty"`
	WorkerName string `json:"worker_name,omitempty"`
	// CanClipboardRead and CanClipboardWrite split can_clipboard for a
	// saved desktop's grant.
	CanClipboardRead  bool `json:"can_clipboard_read,omitempty"`
	CanClipboardWrite bool `json:"can_clipboard_write,omitempty"`
}

type RDPShare struct {
	WorkerID  string `json:"worker_id"`
	Access    string `json:"access"`
	Clipboard bool   `json:"clipboard"`
}

type RDPObserveArgs struct {
	DesktopID    string `json:"desktop_id"`
	Layout       int64  `json:"layout,omitempty"`
	Since        int64  `json:"since,omitempty"`
	Baseline     string `json:"baseline,omitempty"`
	X            int    `json:"x,omitempty"`
	Y            int    `json:"y,omitempty"`
	Width        int    `json:"width,omitempty"`
	Height       int    `json:"height,omitempty"`
	MaxWidth     int    `json:"max_width,omitempty"`
	WaitMS       int    `json:"wait_ms,omitempty"`
	MetadataOnly bool   `json:"metadata_only,omitempty"`
}

type RDPObserveResult struct {
	DesktopID    string `json:"desktop_id"`
	Layout       int64  `json:"layout"`
	Revision     int64  `json:"revision"`
	ScreenWidth  int    `json:"screen_width"`
	ScreenHeight int    `json:"screen_height"`
	ViewX        int    `json:"view_x"`
	ViewY        int    `json:"view_y"`
	ViewWidth    int    `json:"view_width"`
	ViewHeight   int    `json:"view_height"`
	X            int    `json:"x"`
	Y            int    `json:"y"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	PixelWidth   int    `json:"pixel_width"`
	PixelHeight  int    `json:"pixel_height"`
	Baseline     string `json:"baseline,omitempty"`
	Format       string `json:"format,omitempty"`
	Image        string `json:"image,omitempty"`
	Keyframe     bool   `json:"keyframe"`
	Unchanged    bool   `json:"unchanged"`
	Reset        bool   `json:"reset"`
}

type RDPInputArgs struct {
	WriteArgs
	DesktopID string `json:"desktop_id"`
	Layout    int64  `json:"layout"`
	Revision  int64  `json:"revision,omitempty"`
	Kind      string `json:"kind"`
	Key       string `json:"key,omitempty"`
	Ctrl      bool   `json:"ctrl,omitempty"`
	Shift     bool   `json:"shift,omitempty"`
	Alt       bool   `json:"alt,omitempty"`
	Meta      bool   `json:"meta,omitempty"`
	Text      string `json:"text,omitempty"`
	X         int    `json:"x,omitempty"`
	Y         int    `json:"y,omitempty"`
	Button    string `json:"button,omitempty"`
	Delta     int    `json:"delta,omitempty"`
}

type RDPClipboardGetArgs struct {
	DesktopID string `json:"desktop_id"`
}

type RDPClipboardResult struct {
	Text string `json:"text"`
}

type RDPClipboardSetArgs struct {
	WriteArgs
	DesktopID string `json:"desktop_id"`
	Text      string `json:"text"`
}

type RDPClipboardCopyArgs struct {
	WriteArgs
	DesktopID   string `json:"desktop_id"`
	ToDesktopID string `json:"to_desktop_id"`
}

func desktopID(id string) error {
	if !ValidUUIDv7(id) {
		return invalid("desktop_id", "use a current desktop ID from rdp_list")
	}
	return nil
}

func (a RDPManageArgs) Validate() error {
	// Reject irrelevant fields as well as missing fields. In particular a
	// certificate inspection can never carry a password.
	left := a
	left.Action = ""
	saved := a.DesktopWorkerID != ""
	if saved {
		switch a.Action {
		case "inspect", "connect", "pause", "delete", "grant":
		default:
			return invalid("desktop_worker_id", "this action does not name a saved desktop")
		}
		if !ValidUUIDv7(a.DesktopWorkerID) {
			return invalid("desktop_worker_id", "use a desktop Worker ID from rdp_list")
		}
		left.DesktopWorkerID = ""
	}
	switch a.Action {
	case "inspect":
		if saved {
			// The Hub inspects the saved address.
			break
		}
		fallthrough
	case "connect", "forget":
		if a.Address == "" || len(a.Address) > 262 || strings.IndexFunc(a.Address, unicode.IsControl) >= 0 {
			return invalid("address", "enter the RDP host and optional port")
		}
		left.Address = ""
		if a.Action != "inspect" {
			if _, err := hex.DecodeString(a.Fingerprint); err != nil || len(a.Fingerprint) != 64 {
				return invalid("fingerprint", "use the full SHA-256 certificate fingerprint")
			}
			left.Fingerprint = ""
		}
		if a.Action == "connect" {
			if !ValidUUIDv7(a.Challenge) {
				return invalid("challenge", "inspect the server certificate again")
			}
			// A saved desktop signs in with its saved login name, domain
			// and size: only the password comes from the browser.
			if !saved {
				if err := validLogin(a); err != nil {
					return err
				}
				left.Username, left.Domain, left.Width, left.Height = "", "", 0, 0
			}
			if a.Password == "" || len(a.Password) > 4096 || !utf8.ValidString(a.Password) || strings.ContainsRune(a.Password, 0) {
				return invalid("password", "enter the RDP password")
			}
			left.Password, left.Challenge, left.Confirm = "", "", false
		}
	case "save":
		// Save a new definition (address and login) or the live desktop
		// (desktop_id). Never a password.
		if !ValidUUIDv7(a.SaveKey) {
			return invalid("save_key", "send a new UUIDv7 for each Save as Worker")
		}
		left.SaveKey = ""
		if a.DesktopID != "" {
			if err := desktopID(a.DesktopID); err != nil {
				return err
			}
			left.DesktopID = ""
			break
		}
		if a.Address == "" || len(a.Address) > 262 || strings.IndexFunc(a.Address, unicode.IsControl) >= 0 {
			return invalid("address", "enter the RDP host and optional port")
		}
		if err := validLogin(a); err != nil {
			return err
		}
		left.Address, left.Username, left.Domain, left.Width, left.Height = "", "", "", 0, 0
	case "pause", "delete":
		if !saved {
			return invalid("desktop_worker_id", "name the saved desktop Worker")
		}
	case "grant":
		if !saved || !ValidUUIDv7(a.WorkerID) || (a.Access != "view" && a.Access != "control" && a.Access != "remove") ||
			a.Access == "remove" && (a.ClipboardRead || a.ClipboardWrite) || a.ClipboardWrite && a.Access != "control" {
			return invalid("worker_id", "select an approved Worker, view or control, and clipboard write only with control")
		}
		if a.Access != "remove" && (a.WorkerEpoch == nil || *a.WorkerEpoch < 0) {
			return invalid("worker_epoch", "choose the Worker again: send its enrollment generation from rdp_list")
		}
		left.WorkerID, left.Access, left.ClipboardRead, left.ClipboardWrite, left.WorkerEpoch = "", "", false, false, nil
	case "disconnect", "share":
		if err := desktopID(a.DesktopID); err != nil {
			return err
		}
		left.DesktopID = ""
		if a.Action == "share" {
			if !ValidUUIDv7(a.WorkerID) || (a.Access != "view" && a.Access != "control" && a.Access != "remove") || a.Access == "remove" && a.Clipboard {
				return invalid("worker_id", "select an approved Worker and a valid desktop permission")
			}
			left.WorkerID, left.Access, left.Clipboard = "", "", false
		}
	default:
		return invalid("action", "choose inspect, connect, disconnect, share, forget, save, pause, delete or grant")
	}
	if left != (RDPManageArgs{}) {
		return invalid("action", "unexpected fields for this desktop action")
	}
	return nil
}

func validLogin(a RDPManageArgs) error {
	if strings.TrimSpace(a.Username) == "" || len(a.Username) > 256 || len(a.Domain) > 255 ||
		!utf8.ValidString(a.Username+a.Domain) || strings.IndexFunc(a.Username+a.Domain, unicode.IsControl) >= 0 {
		return invalid("username", "enter a valid RDP username and optional domain")
	}
	if (a.Width != 0 || a.Height != 0) && (a.Width < 320 || a.Width > 2560 || a.Height < 240 || a.Height > 1600) {
		return invalid("width", "choose a desktop size between 320x240 and 2560x1600")
	}
	return nil
}

func (a RDPObserveArgs) Validate() error {
	if err := desktopID(a.DesktopID); err != nil {
		return err
	}
	if a.Layout < 0 || a.Since < 0 || len(a.Baseline) > 128 || a.WaitMS < 0 || a.WaitMS > 10000 {
		return invalid("since", "use a valid baseline and wait up to 10000 milliseconds")
	}
	if a.X < 0 || a.Y < 0 || a.X >= 4096 || a.Y >= 2160 || a.Width < 0 || a.Height < 0 || a.Width > 4096-a.X || a.Height > 2160-a.Y ||
		(a.Width == 0) != (a.Height == 0) || a.Width == 0 && (a.X != 0 || a.Y != 0) || a.MaxWidth < 0 || a.MaxWidth > 4096 {
		return invalid("width", "choose the full display or a bounded rectangle in native pixels")
	}
	return nil
}

func validateDesktopWrite(id string, w WriteArgs) error {
	if err := desktopID(id); err != nil {
		return err
	}
	if w.Force {
		return invalid("force", "a desktop operation cannot be forced")
	}
	return w.Validate()
}

func ValidRDPKey(k string) bool {
	switch k {
	case "Escape", "Backspace", "Tab", "Enter", "Space", "Minus", "Equal", "BracketLeft", "BracketRight", "Backslash", "IntlBackslash", "Semicolon", "Quote", "Backquote", "Comma", "Period", "Slash", "Insert", "Delete", "Home", "End", "PageUp", "PageDown", "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight", "CapsLock", "NumLock", "ScrollLock", "ControlLeft", "ControlRight", "ShiftLeft", "ShiftRight", "AltLeft", "AltRight", "MetaLeft", "MetaRight", "ContextMenu", "NumpadDecimal", "NumpadAdd", "NumpadSubtract", "NumpadMultiply", "NumpadDivide", "NumpadEnter", "Pause":
		return true
	}
	if len(k) == 4 && strings.HasPrefix(k, "Key") && k[3] >= 'A' && k[3] <= 'Z' {
		return true
	}
	for _, prefix := range []string{"Digit", "Numpad"} {
		if len(k) == len(prefix)+1 && strings.HasPrefix(k, prefix) && k[len(prefix)] >= '0' && k[len(prefix)] <= '9' {
			return true
		}
	}
	if n, ok := strings.CutPrefix(k, "F"); ok {
		f, err := strconv.Atoi(n)
		return err == nil && f >= 1 && f <= 12 && strconv.Itoa(f) == n
	}
	return false
}

func (a RDPInputArgs) Validate() error {
	if err := validateDesktopWrite(a.DesktopID, a.WriteArgs); err != nil {
		return err
	}
	if a.Layout <= 0 || a.Revision < 0 {
		return invalid("layout", "use the display layout returned by rdp_observe")
	}
	pointer := a.X != 0 || a.Y != 0 || a.Delta != 0 || a.Button != ""
	switch a.Kind {
	case "key":
		if !pointer && a.Text == "" && ValidRDPKey(a.Key) {
			return nil
		}
	case "text":
		if !pointer && a.Key == "" && !a.Alt && !a.Ctrl && !a.Meta && !a.Shift && a.Text != "" && len(a.Text) <= RDPMaxTextBytes && utf8.ValidString(a.Text) &&
			strings.IndexFunc(a.Text, func(r rune) bool { return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t' }) < 0 {
			return nil
		}
	case "click", "move", "down", "up", "wheel":
		if a.Key != "" || a.Text != "" || a.X < 0 || a.Y < 0 || a.X >= 4096 || a.Y >= 2160 {
			break
		}
		if a.Kind == "move" && a.Delta == 0 && a.Button == "" {
			return nil
		}
		if a.Kind == "wheel" && a.Button == "" && a.Delta != 0 && a.Delta >= -10 && a.Delta <= 10 {
			return nil
		}
		if (a.Kind == "click" || a.Kind == "down" || a.Kind == "up") && (a.Button == "left" || a.Button == "right" || a.Button == "middle") && a.Delta == 0 {
			return nil
		}
	}
	return invalid("kind", "choose a supported key chord, text or pointer event")
}

func (a RDPClipboardGetArgs) Validate() error { return desktopID(a.DesktopID) }
func (a RDPClipboardSetArgs) Validate() error {
	if err := validateDesktopWrite(a.DesktopID, a.WriteArgs); err != nil {
		return err
	}
	if a.Text == "" || len(a.Text) > RDPMaxClipboardBytes || !utf8.ValidString(a.Text) || strings.ContainsRune(a.Text, 0) {
		return invalid("text", "send 1 to 131072 bytes of Unicode clipboard text without NUL")
	}
	return nil
}
func (a RDPClipboardCopyArgs) Validate() error {
	if err := validateDesktopWrite(a.DesktopID, a.WriteArgs); err != nil {
		return err
	}
	if !ValidUUIDv7(a.ToDesktopID) || a.ToDesktopID == a.DesktopID {
		return invalid("to_desktop_id", "choose another active desktop")
	}
	return nil
}

func init() {
	read := MustActionSet(ActionRead)
	operate := MustActionSet(ActionOperate)
	guards := []Guard{{Name: "desktop_access", Class: GuardKeep, Reads: "desktop.access"}, {Name: "desktop_identity", Class: GuardKeep, Reads: "desktop.layout"}, {Name: "desktop_writer", Class: GuardKeep, Reads: "desktop.writer"}}
	for _, o := range []Op{
		{Name: OpRDPManage, Summary: "Open, trust, share, save as a desktop Worker, grant or close an RDP desktop from the administrator's own Hub browser.", Scope: ScopeHub, Actions: MustActionSet(ActionManage), Mutates: true, SessionOnly: true, Args: reflect.TypeFor[RDPManageArgs](), Result: reflect.TypeFor[RDPManageResult]()},
		{Name: OpRDPList, Summary: "List live RDP desktops explicitly available to this caller, their current display geometry and the desktop Worker (worker_id, worker_name) each belongs to.", Scope: ScopeHub, Actions: read, Args: reflect.TypeFor[RDPListArgs](), Result: reflect.TypeFor[RDPListResult]()},
		{Name: OpRDPObserve, Summary: "Observe an RDP desktop or a native pixel region. Reuse layout, since (revision) and baseline for changes only. Wait up to 10000 ms.", Scope: ScopeHub, Actions: read, Args: reflect.TypeFor[RDPObserveArgs](), Result: reflect.TypeFor[RDPObserveResult]()},
		{Name: OpRDPInput, Summary: "Send one key chord, text, click, move, down, up or wheel event to a permitted desktop. Use the current layout and absolute native coordinates.", Scope: ScopeHub, Actions: operate, Write: true, Guards: guards, Args: reflect.TypeFor[RDPInputArgs](), Result: reflect.TypeFor[WriteResult]()},
		{Name: OpRDPClipboardGet, Summary: "Return shared clipboard text to the caller, including any client transcript. Prefer rdp_clipboard_copy for transfers.", Scope: ScopeHub, Actions: read, Args: reflect.TypeFor[RDPClipboardGetArgs](), Result: reflect.TypeFor[RDPClipboardResult]()},
		{Name: OpRDPClipboardSet, Summary: "Offer Unicode text to the permitted desktop clipboard without pressing any keys.", Scope: ScopeHub, Actions: operate, Write: true, Guards: guards, Args: reflect.TypeFor[RDPClipboardSetArgs](), Result: reflect.TypeFor[WriteResult]()},
		{Name: OpRDPClipboardCopy, Summary: "Transfer clipboard text directly between two permitted RDP desktops without returning the content.", Scope: ScopeHub, Actions: operate, Write: true, Guards: guards, Args: reflect.TypeFor[RDPClipboardCopyArgs](), Result: reflect.TypeFor[WriteResult]()},
	} {
		Register(o)
	}
}
