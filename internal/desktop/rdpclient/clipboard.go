package rdpclient

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

const (
	maxClipboardText = 128 << 10
	clipboardWait    = 800 * time.Millisecond
)

// ReadClipboard explicitly requests current Unicode text from the remote peer.
// A peer may decline or fail to answer. A pending response is fenced across a
// timeout so a later read cannot receive the earlier operation's text.
func (c *Client) ReadClipboard() (string, error) {
	if err := c.connectionState(); err != nil {
		return "", err
	}
	if c.pumping || !c.protocol.ClipboardReady() {
		return "", errClipboardUnavailable
	}
	// CLIPRDR has no request ID. The text-only callback does not fire
	// for a declined or empty value. After a timeout, use one additional
	// explicit read to drain any older reply before asking for fresh text.
	// An unsolicited format list must never leave a callback armed.
	if c.drainClipboard {
		if _, err := c.requestText(); err != nil {
			return "", err
		}
		c.drainClipboard = false
	}
	return c.requestText()
}

func (c *Client) requestText() (string, error) {
	done := false
	defer func() { c.protocol.OnClipboard = nil }()
	var text string
	var resultErr error
	c.protocol.OnClipboard = func(value string) {
		done = true
		c.protocol.OnClipboard = nil
		switch {
		case len(value) > maxClipboardText:
			resultErr = errClipboardTooLarge
		case !utf8.ValidString(value) || strings.ContainsRune(value, 0):
			resultErr = errClipboardUnavailable
		default:
			text = strings.ReplaceAll(value, "\r\n", "\n")
		}
	}
	if err := c.protocol.RequestClipboard(); err != nil || c.wire.writeError.Load() {
		c.failure = errDisconnected
		_ = c.wire.Close()
		return "", c.failure
	}
	deadline := time.Now().Add(clipboardWait)
	for !done {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			c.drainClipboard = true
			return "", errTimeout
		}
		if err := c.Pump(remaining); err != nil {
			return "", err
		}
	}
	return text, resultErr
}

// WriteClipboard offers Unicode text to the remote peer. It does not send a
// paste keystroke or assume that a remote application consumed the offer.
func (c *Client) WriteClipboard(text string) ops.WriteResult {
	if err := c.connectionState(); err != nil {
		return refuse(err)
	}
	if c.pumping || !c.protocol.ClipboardReady() {
		return refuse(errClipboardUnavailable)
	}
	if len(text) > maxClipboardText {
		return refuse(errClipboardTooLarge)
	}
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return refuse(errInputInvalid)
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	before := c.wire.written.Load()
	if err := c.protocol.SetClipboard(text); err != nil || c.wire.writeError.Load() {
		c.failure = errDisconnected
		_ = c.wire.Close()
		return uncertain(c.failure)
	}
	if c.wire.written.Load() == before {
		return refuse(errClipboardUnavailable)
	}
	return ops.WriteResult{Outcome: ops.OutcomeDelivered, Note: "Clipboard offered."}
}
