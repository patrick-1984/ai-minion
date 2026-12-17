package canvas

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"sync"
	"time"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const (
	maxWidth       = 4096
	maxHeight      = 2160
	maxHistory     = 64
	maxDamageRects = 64
)

var (
	// ErrClosed means the desktop ended while an observation was pending.
	ErrClosed = errors.New("desktop disconnected")
	// ErrUnavailable means the desktop has no supported framebuffer.
	ErrUnavailable = errors.New("desktop framebuffer unavailable")
)

// Canvas owns the latest desktop pixels and a bounded record of changed regions.
type Canvas struct {
	mu        sync.Mutex
	desktopID string
	namespace [sha256.Size]byte
	frame     *image.RGBA
	layout    int64
	revision  int64
	history   [maxHistory]damage
	retained  int64
	changed   chan struct{}
	done      chan struct{}
	closed    bool
}

type damage struct {
	bounds image.Rectangle
	rects  [maxDamageRects]image.Rectangle
	count  int
}

// New creates an empty canvas for one live desktop identity.
func New(desktopID string) *Canvas {
	return &Canvas{
		desktopID: desktopID,
		namespace: sha256.Sum256([]byte(desktopID)),
		changed:   make(chan struct{}),
		done:      make(chan struct{}),
	}
}

// Paint copies changed pixels from a complete framebuffer. Dirty uses the
// source image's coordinate space. A new framebuffer size copies the whole
// image because the preceding damage history no longer applies.
func (c *Canvas) Paint(src *image.RGBA, dirty image.Rectangle) {
	if src == nil {
		return
	}

	width, height := src.Bounds().Dx(), src.Bounds().Dy()
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return
	}
	if !validFrame(src, width, height) {
		if c.frame != nil {
			c.resetLocked(nil)
		}
		return
	}
	if c.frame == nil || c.frame.Rect.Dx() != width || c.frame.Rect.Dy() != height {
		frame := image.NewRGBA(image.Rect(0, 0, width, height))
		for y := 0; y < height; y++ {
			copy(frame.Pix[y*frame.Stride:y*frame.Stride+width*4], src.Pix[y*src.Stride:y*src.Stride+width*4])
		}
		c.resetLocked(frame)
		return
	}

	dirty = dirty.Intersect(src.Bounds()).Sub(src.Bounds().Min)
	if dirty.Empty() {
		return
	}
	change := copyDamage(c.frame, src, dirty)
	if change.bounds.Empty() {
		return
	}
	c.revision++
	c.history[c.revision%maxHistory] = change
	c.retained = min(c.retained+1, maxHistory)
	c.notifyLocked()
}

func validFrame(src *image.RGBA, width, height int) bool {
	// Use a quotient check so a malformed stride cannot overflow a multiplication.
	return width > 0 && width <= maxWidth && height > 0 && height <= maxHeight &&
		src.Stride >= width*4 && len(src.Pix) >= width*4 &&
		height-1 <= (len(src.Pix)-width*4)/src.Stride
}

func (c *Canvas) resetLocked(frame *image.RGBA) {
	c.frame = frame
	c.layout++
	c.revision++
	c.retained = 0
	c.notifyLocked()
}

func (c *Canvas) notifyLocked() {
	close(c.changed)
	c.changed = make(chan struct{})
}

// Geometry returns the current layout, revision, and native dimensions.
func (c *Canvas) Geometry() (layout, revision int64, width, height int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.frame != nil {
		width, height = c.frame.Rect.Dx(), c.frame.Rect.Dy()
	}
	return c.layout, c.revision, width, height
}

// Close releases the framebuffer and wakes all pending observations.
func (c *Canvas) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.closed {
		c.closed = true
		c.frame = nil
		close(c.done)
		close(c.changed)
	}
}

func copyDamage(dst, src *image.RGBA, dirty image.Rectangle) damage {
	var change damage
	for y := dirty.Min.Y; y < dirty.Max.Y; y++ {
		x0, x1 := dirty.Min.X*4, dirty.Max.X*4
		source := src.Pix[y*src.Stride+x0 : y*src.Stride+x1]
		target := dst.Pix[y*dst.Stride+x0 : y*dst.Stride+x1]
		if bytes.Equal(source, target) {
			continue
		}
		for offset := 0; offset < len(source); {
			if samePixel(source[offset:], target[offset:]) {
				offset += 4
				continue
			}
			start := offset
			for offset < len(source) && !samePixel(source[offset:], target[offset:]) {
				offset += 4
			}
			copy(target[start:offset], source[start:offset])
			change.add(image.Rect(dirty.Min.X+start/4, y, dirty.Min.X+offset/4, y+1))
		}
	}
	return change
}

func samePixel(a, b []byte) bool {
	return binary.NativeEndian.Uint32(a) == binary.NativeEndian.Uint32(b)
}

func (d *damage) add(rect image.Rectangle) {
	d.bounds = d.bounds.Union(rect)
	if d.count > len(d.rects) {
		return
	}
	for i := d.count - 1; i >= 0; i-- {
		prev := &d.rects[i]
		if prev.Min.X == rect.Min.X && prev.Max.X == rect.Max.X && prev.Max.Y == rect.Min.Y {
			prev.Max.Y = rect.Max.Y
			return
		}
	}
	if d.count < len(d.rects) {
		d.rects[d.count] = rect
	}
	d.count++
}

func (d *damage) inside(view image.Rectangle) image.Rectangle {
	if d.count > len(d.rects) {
		return d.bounds.Intersect(view)
	}
	var dirty image.Rectangle
	for _, rect := range d.rects[:d.count] {
		dirty = dirty.Union(rect.Intersect(view))
	}
	return dirty
}

type observation struct {
	result  ops.RDPObserveResult
	view    image.Rectangle
	image   image.Rectangle
	unready bool
}

// Observe returns one image or a metadata update. A caller can wait for damage
// inside its view without holding the framebuffer lock or an encoding slot.
func (c *Canvas) Observe(ctx context.Context, args ops.RDPObserveArgs) (ops.RDPObserveResult, error) {
	if err := args.Validate(); err != nil {
		return ops.RDPObserveResult{}, err
	}
	if args.DesktopID != c.desktopID {
		return ops.RDPObserveResult{}, &ops.ArgumentError{Field: "desktop_id", Reason: "observation belongs to another desktop"}
	}
	var timer *time.Timer
	var timeout <-chan time.Time
	if args.WaitMS > 0 && !args.MetadataOnly {
		timer = time.NewTimer(time.Duration(args.WaitMS) * time.Millisecond)
		timeout = timer.C
		defer timer.Stop()
	}

	for {
		if err := ctx.Err(); err != nil {
			return ops.RDPObserveResult{}, err
		}
		c.mu.Lock()
		plan, err := c.planLocked(args)
		changed := c.changed
		c.mu.Unlock()
		if err != nil {
			return ops.RDPObserveResult{}, err
		}
		if args.MetadataOnly || plan.result.Reset {
			return plan.result, nil
		}
		if !plan.image.Empty() {
			// A crop selected without an epoch is still tied to the layout
			// visible when the observation began.
			if args.Width > 0 && args.Layout == 0 {
				args.Layout = plan.result.Layout
			}
			result, retry, err := c.capture(ctx, args)
			if retry {
				continue
			}
			return result, err
		}
		if timeout == nil {
			if plan.unready {
				return ops.RDPObserveResult{}, ErrUnavailable
			}
			return plan.result, nil
		}
		if plan.result.Unchanged {
			// Outside-view changes are already accounted for. A long wait
			// can continue from this revision even as older damage expires.
			args.Layout = plan.result.Layout
			args.Since = plan.result.Revision
			args.Baseline = plan.result.Baseline
		}

		select {
		case <-ctx.Done():
			return ops.RDPObserveResult{}, ctx.Err()
		case <-changed:
		case <-timeout:
			// Recheck the revision and layout after the last wait.
			timeout = nil
		}
	}
}

func (c *Canvas) planLocked(args ops.RDPObserveArgs) (observation, error) {
	if c.closed {
		return observation{}, ErrClosed
	}
	result := ops.RDPObserveResult{DesktopID: c.desktopID, Layout: c.layout, Revision: c.revision}
	if c.frame != nil {
		result.ScreenWidth = c.frame.Rect.Dx()
		result.ScreenHeight = c.frame.Rect.Dy()
	}
	if args.Width > 0 && args.Layout != 0 && args.Layout != c.layout && c.layout != 0 {
		result.Reset = true
		return observation{result: result}, nil
	}
	if c.frame == nil {
		return observation{result: result, unready: true}, nil
	}

	view := c.frame.Rect
	if args.Width > 0 {
		if args.X > view.Dx()-args.Width || args.Y > view.Dy()-args.Height {
			return observation{}, &ops.ArgumentError{Field: "view", Reason: "crop is outside the desktop"}
		}
		view = image.Rect(args.X, args.Y, args.X+args.Width, args.Y+args.Height)
	}
	result.ViewX, result.ViewY = view.Min.X, view.Min.Y
	result.ViewWidth, result.ViewHeight = view.Dx(), view.Dy()
	if args.MetadataOnly {
		return observation{result: result, view: view}, nil
	}

	result.Baseline = c.baseline(view, args.MaxWidth, c.revision)
	switch {
	case args.Layout != c.layout || args.Since == 0 || args.Since > c.revision ||
		c.revision-args.Since > c.retained || args.Baseline != c.baseline(view, args.MaxWidth, args.Since):
		result.Keyframe = true
		return observation{result: result, view: view, image: view}, nil
	default:
		var dirty image.Rectangle
		for rev := args.Since + 1; rev <= c.revision; rev++ {
			dirty = dirty.Union(c.history[rev%maxHistory].inside(view))
		}
		result.Unchanged = dirty.Empty()
		return observation{result: result, view: view, image: dirty}, nil
	}
}

func (c *Canvas) baseline(view image.Rectangle, maxWidth int, revision int64) string {
	var data [sha256.Size + 7*8]byte
	copy(data[:], c.namespace[:])
	values := [...]int64{c.layout, revision, int64(view.Min.X), int64(view.Min.Y),
		int64(view.Max.X), int64(view.Max.Y), int64(maxWidth)}
	for i, value := range values {
		binary.LittleEndian.PutUint64(data[sha256.Size+i*8:], uint64(value))
	}
	hash := sha256.Sum256(data[:])
	return hex.EncodeToString(hash[:])
}
