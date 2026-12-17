package rdpclient

import (
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"image"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gen2brain/rdp"
	"github.com/gen2brain/rdp/bitmap"
	"github.com/gen2brain/rdp/x224"
)

const (
	startupTime    = 20 * time.Second
	maxPumpWait    = 50 * time.Millisecond
	socketWriteTTL = 2 * time.Second
	maxWidth       = 4096
	maxHeight      = 2160
)

// Config contains the local connection parameters and the mandatory SHA-256
// certificate pin. Fields may contain private information.
type Config struct {
	Address     string
	DialAddress string // optional numeric IP and port authorized for this connection
	Username    string
	Domain      string
	Password    string `json:"-"`
	// PasswordPrompt runs once, after transport and certificate checks.
	PasswordPrompt func() (string, error) `json:"-"`
	Fingerprint    string
	Width          int
	Height         int
	RequireNLA     bool
}

// State reports transport, remote logon and clipboard availability separately.
type State struct {
	Security      string
	Authenticated bool
	Clipboard     bool
}

// Client is a live desktop. Its caller owns the session goroutine.
type Client struct {
	ctx            context.Context
	wire           *sessionConn
	stop           func() bool
	protocol       *rdp.Client
	state          State
	paint          func(*image.RGBA, image.Rectangle)
	frame          *image.RGBA
	gfx            *graphics
	pumping        bool
	closed         bool
	failure        error
	buttons        map[rdp.MouseButton]bool
	pointer        image.Point
	drainClipboard bool
}

// sessionConn bounds socket writes and records their results. The upstream
// clipboard API does not expose errors from sending a format list.
type sessionConn struct {
	net.Conn
	bounded           atomic.Bool
	written           atomic.Uint64
	writeError        atomic.Bool
	operationDeadline atomic.Int64
}

func (c *sessionConn) Write(data []byte) (int, error) {
	if c.bounded.Load() {
		deadline := time.Now().Add(socketWriteTTL)
		if limit := c.operationDeadline.Load(); limit != 0 {
			operation := time.Unix(0, limit)
			if operation.Before(deadline) {
				deadline = operation
			}
		}
		if err := c.SetWriteDeadline(deadline); err != nil {
			c.writeError.Store(true)
			return 0, err
		}
	}
	n, err := c.Conn.Write(data)
	if n > 0 {
		c.written.Add(uint64(n))
	}
	if err != nil {
		c.writeError.Store(true)
	}
	return n, err
}

// Open connects using the pinned certificate and waits for a painted desktop.
// The context governs the whole connection. The paint callback must copy any
// pixels it retains before returning.
func Open(ctx context.Context, cfg Config, paint func(*image.RGBA, image.Rectangle)) (_ *Client, finalErr error) {
	_, route, err := checkedRoute(cfg.Address, cfg.DialAddress)
	if err != nil {
		return nil, err
	}
	pin, err := hex.DecodeString(cfg.Fingerprint)
	if err != nil || len(pin) != 32 || cfg.Fingerprint != strings.ToLower(cfg.Fingerprint) ||
		cfg.Username == "" || cfg.Password == "" && cfg.PasswordPrompt == nil || strings.ContainsRune(cfg.Username, 0) ||
		strings.ContainsRune(cfg.Password, 0) || strings.ContainsRune(cfg.Domain, 0) ||
		cfg.Width < 320 || cfg.Width > 2560 || cfg.Height < 240 || cfg.Height > 1600 {
		return nil, errInputInvalid
	}
	opening, cancelOpen := context.WithTimeout(ctx, startupTime)
	defer cancelOpen()
	c := &Client{ctx: ctx, paint: paint, buttons: make(map[rdp.MouseButton]bool)}
	var stopStartup func() bool
	defer func() {
		if stopStartup != nil {
			stopStartup()
		}
		if recover() != nil {
			finalErr = errProtocol
		}
		if finalErr != nil {
			_ = c.Close()
		}
	}()

	c.gfx = newGraphics(c)
	password, prompt := cfg.Password, cfg.PasswordPrompt
	cfg.Password, cfg.PasswordPrompt = "", nil
	c.protocol = rdp.NewClient(cfg.Address, cfg.Domain, cfg.Username, "",
		rdp.WithClientName("Minion"), rdp.WithTimeout(startupTime),
		rdp.WithDesktopSize(uint16(cfg.Width), uint16(cfg.Height)),
		rdp.WithGFX(c.gfx, rdp.GFXOptions{}),
		rdp.WithDialer(func(network, address string) (net.Conn, error) {
			if network != "tcp" || address != cfg.Address || c.wire != nil {
				return nil, errUnsupported
			}
			var dialer net.Dialer
			conn, err := dialer.DialContext(opening, network, route)
			if err != nil {
				return nil, networkCode(opening, err, errUnavailable)
			}
			c.wire = &sessionConn{Conn: conn}
			c.stop = context.AfterFunc(ctx, func() { _ = conn.Close() })
			stopStartup = context.AfterFunc(opening, func() { _ = conn.Close() })
			return c.wire, nil
		}),
		rdp.WithServerCertCheck(func(observed string) error {
			security, err := securityMode(c.protocol.SelectedProtocol())
			if err != nil || cfg.RequireNLA && security != "nla" {
				return errUnsupported
			}
			digest, err := hex.DecodeString(observed)
			if err != nil || subtle.ConstantTimeCompare(digest, pin) != 1 {
				return errCertificateChanged
			}
			c.state.Security = security
			return nil
		}),
		rdp.WithPasswordPrompt(func() (string, error) {
			if c.state.Security == "" || opening.Err() != nil {
				return "", errCertificateChanged
			}
			secret, ask := password, prompt
			password, prompt = "", nil
			if ask != nil {
				var err error
				secret, err = ask()
				if err != nil {
					return "", errDisconnected
				}
			}
			if secret == "" || len(secret) > 4096 || strings.ContainsRune(secret, 0) {
				return "", errInputInvalid
			}
			return secret, nil
		}),
	)
	c.protocol.OnLogon = func() { c.state.Authenticated = true }
	c.protocol.OnBitmap = c.bitmapPaint
	if err := c.protocol.Connect(); err != nil {
		return nil, connectionError(opening, err)
	}
	if c.state.Security == "nla" {
		c.state.Authenticated = true
	}
	c.wire.bounded.Store(true)
	for c.frame == nil {
		if err := opening.Err(); err != nil {
			return nil, networkCode(opening, err, errTimeout)
		}
		if err := c.Pump(maxPumpWait); err != nil {
			return nil, networkCode(opening, err, err)
		}
	}
	if err := opening.Err(); err != nil {
		return nil, networkCode(opening, err, errTimeout)
	}
	return c, nil
}

func connectionError(ctx context.Context, err error) error {
	for _, code := range []error{errCertificateChanged, errUnsupported, errUnavailable, errTimeout, errDisconnected} {
		if errors.Is(err, code) {
			return code
		}
	}
	if errors.Is(err, x224.ErrStandardRDPSecurity) {
		return errUnsupported
	}
	// The RDP library returns CredSSP errors as text. Use fixed protocol status
	// tokens for classification and never expose the original diagnostic.
	detail := err.Error()
	if strings.Contains(detail, "STATUS_LOGON_FAILURE") || strings.Contains(detail, "STATUS_WRONG_PASSWORD") ||
		strings.Contains(detail, "STATUS_ACCOUNT_RESTRICTION") || strings.Contains(detail, "STATUS_ACCOUNT_LOCKED_OUT") ||
		strings.Contains(detail, "STATUS_ACCOUNT_DISABLED") || strings.Contains(detail, "STATUS_PASSWORD_EXPIRED") {
		return errAuthenticationFailed
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return networkCode(ctx, err, errDisconnected)
	}
	return networkCode(ctx, err, errProtocol)
}

// State reports current transport, authentication and CLIPRDR availability.
func (c *Client) State() State {
	state := c.state
	state.Clipboard = c.failure == nil && !c.closed && c.ctx.Err() == nil && c.protocol.ClipboardReady()
	return state
}

// Pump processes pending protocol events and synchronously emits damage.
func (c *Client) Pump(wait time.Duration) (err error) {
	if err := c.connectionState(); err != nil {
		return err
	}
	if c.pumping {
		return errProtocol
	}
	c.pumping = true
	defer func() {
		c.pumping = false
		if recover() != nil {
			c.failure = errProtocol
			err = c.failure
		}
		if c.failure != nil {
			_ = c.wire.Close()
		}
	}()
	if _, err := c.protocol.PumpFrame(min(max(wait, 0), maxPumpWait)); err != nil {
		c.failure = connectionError(c.ctx, err)
	}
	if c.failure == nil && c.wire.writeError.Load() {
		c.failure = errDisconnected
	}
	return c.failure
}

func (c *Client) connectionState() error {
	if c.closed || c.ctx.Err() != nil {
		return errDisconnected
	}
	return c.failure
}

// Close ends the connection and releases pressed buttons while the socket works.
func (c *Client) Close() error {
	if c.closed {
		return nil
	}
	if c.connectionState() == nil && c.wire != nil && c.wire.bounded.Load() {
		for button := range c.buttons {
			_ = c.protocol.MouseButton(button, false, uint16(c.pointer.X), uint16(c.pointer.Y))
		}
	}
	c.closed = true
	if c.stop != nil {
		c.stop()
	}
	if c.protocol != nil {
		_ = c.protocol.Close()
	}
	if c.wire != nil {
		_ = c.wire.Close()
	}
	return nil
}

func (c *Client) bitmapPaint(rects []bitmap.Rect) {
	if c.gfx.presented {
		return
	}
	var changed image.Rectangle
	for _, rect := range rects {
		changed = changed.Union(image.Rect(rect.DestLeft, rect.DestTop, rect.DestLeft+rect.Width, rect.DestTop+rect.Height))
	}
	c.publishPixels(c.protocol.Framebuffer(), changed)
}

func validGeometry(width, height int) bool {
	return width > 0 && width <= maxWidth && height > 0 && height <= maxHeight
}

func (c *Client) publishPixels(source *image.RGBA, damage image.Rectangle) {
	if c.failure != nil || source == nil {
		return
	}
	bounds := source.Bounds()
	if !validGeometry(bounds.Dx(), bounds.Dy()) {
		c.failure = errProtocol
		return
	}
	damage = damage.Intersect(bounds)
	if damage.Empty() {
		return
	}
	if c.frame == nil || c.frame.Bounds() != bounds {
		c.frame = image.NewRGBA(bounds)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			from := source.PixOffset(bounds.Min.X, y)
			to := c.frame.PixOffset(bounds.Min.X, y)
			row := c.frame.Pix[to : to+bounds.Dx()*4]
			copy(row, source.Pix[from:from+len(row)])
			for i := 3; i < len(row); i += 4 {
				row[i] = 0xff
			}
		}
		damage = bounds
	} else {
		damage = applyDamage(c.frame, source, damage)
	}
	if c.paint != nil && !damage.Empty() {
		c.paint(c.frame, damage)
	}
}

func applyDamage(target, source *image.RGBA, area image.Rectangle) image.Rectangle {
	minX, minY, maxX, maxY := area.Max.X, area.Max.Y, area.Min.X, area.Min.Y
	for y := area.Min.Y; y < area.Max.Y; y++ {
		from := source.PixOffset(area.Min.X, y)
		to := target.PixOffset(area.Min.X, y)
		src := source.Pix[from : from+area.Dx()*4]
		dst := target.Pix[to : to+len(src)]
		for i := 0; i < len(src); i += 4 {
			if dst[i] == src[i] && dst[i+1] == src[i+1] && dst[i+2] == src[i+2] {
				continue
			}
			x := area.Min.X + i/4
			minX, minY = min(x, minX), min(y, minY)
			maxX, maxY = max(x+1, maxX), max(y+1, maxY)
			copy(dst[i:i+3], src[i:i+3])
		}
	}
	if minX >= maxX || minY >= maxY {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX, maxY)
}
