package rdpclient

import (
	"image"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gen2brain/rdp"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

type scanCode struct {
	value    byte
	extended bool
}

var namedKeys = map[string]scanCode{
	"Escape": {0x01, false}, "Backspace": {0x0e, false}, "Tab": {0x0f, false},
	"Enter": {0x1c, false}, "Space": {0x39, false}, "Minus": {0x0c, false}, "Equal": {0x0d, false},
	"BracketLeft": {0x1a, false}, "BracketRight": {0x1b, false}, "Backslash": {0x2b, false},
	"IntlBackslash": {0x56, false}, "Semicolon": {0x27, false}, "Quote": {0x28, false},
	"Backquote": {0x29, false}, "Comma": {0x33, false}, "Period": {0x34, false}, "Slash": {0x35, false},
	"Insert": {0x52, true}, "Delete": {0x53, true}, "Home": {0x47, true}, "End": {0x4f, true},
	"PageUp": {0x49, true}, "PageDown": {0x51, true}, "ArrowUp": {0x48, true},
	"ArrowDown": {0x50, true}, "ArrowLeft": {0x4b, true}, "ArrowRight": {0x4d, true},
	"CapsLock": {0x3a, false}, "NumLock": {0x45, false}, "ScrollLock": {0x46, false},
	"ControlLeft": {0x1d, false}, "ControlRight": {0x1d, true}, "ShiftLeft": {0x2a, false},
	"ShiftRight": {0x36, false}, "AltLeft": {0x38, false}, "AltRight": {0x38, true},
	"MetaLeft": {0x5b, true}, "MetaRight": {0x5c, true}, "ContextMenu": {0x5d, true},
	"NumpadDecimal": {0x53, false}, "NumpadAdd": {0x4e, false}, "NumpadSubtract": {0x4a, false},
	"NumpadMultiply": {0x37, false}, "NumpadDivide": {0x35, true}, "NumpadEnter": {0x1c, true},
	"F1": {0x3b, false}, "F2": {0x3c, false}, "F3": {0x3d, false}, "F4": {0x3e, false},
	"F5": {0x3f, false}, "F6": {0x40, false}, "F7": {0x41, false}, "F8": {0x42, false},
	"F9": {0x43, false}, "F10": {0x44, false}, "F11": {0x57, false}, "F12": {0x58, false},
}

var alphabetKeys = [...]byte{
	0x1e, 0x30, 0x2e, 0x20, 0x12, 0x21, 0x22, 0x23, 0x17, 0x24, 0x25, 0x26, 0x32,
	0x31, 0x18, 0x19, 0x10, 0x13, 0x1f, 0x14, 0x16, 0x2f, 0x11, 0x2d, 0x15, 0x2c,
}
var digitKeys = [...]byte{0x0b, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a}
var numpadKeys = [...]byte{0x52, 0x4f, 0x50, 0x51, 0x4b, 0x4c, 0x4d, 0x47, 0x48, 0x49}

func keyScan(code string) (scanCode, bool) {
	switch {
	case len(code) == 4 && strings.HasPrefix(code, "Key") && code[3] >= 'A' && code[3] <= 'Z':
		return scanCode{value: alphabetKeys[code[3]-'A']}, true
	case len(code) == 6 && strings.HasPrefix(code, "Digit") && code[5] >= '0' && code[5] <= '9':
		return scanCode{value: digitKeys[code[5]-'0']}, true
	case len(code) == 7 && strings.HasPrefix(code, "Numpad") && code[6] >= '0' && code[6] <= '9':
		return scanCode{value: numpadKeys[code[6]-'0']}, true
	default:
		key, ok := namedKeys[code]
		return key, ok
	}
}

func refuse(reason error) ops.WriteResult {
	return ops.WriteResult{Outcome: ops.OutcomeFailedNotSent, Reason: ErrorCode(reason)}
}

func uncertain(reason error) ops.WriteResult {
	return ops.WriteResult{Outcome: ops.OutcomeUnknown, Reason: ErrorCode(reason)}
}

// Input submits a key chord, text or pointer event to the current desktop.
func (c *Client) Input(args ops.RDPInputArgs) ops.WriteResult {
	if err := c.connectionState(); err != nil {
		return refuse(err)
	}
	if c.pumping || c.frame == nil {
		return refuse(errUnavailable)
	}
	switch args.Kind {
	case "key":
		steps, ok := c.keySteps(args.Key)
		if !ok {
			return refuse(errInputInvalid)
		}
		return c.sendChord(args, steps)
	case "text":
		return c.sendText(args.Text)
	case "move", "click", "down", "up", "wheel":
		return c.sendPointer(args)
	default:
		return refuse(errInputInvalid)
	}
}

func (c *Client) keySteps(key string) ([]func() error, bool) {
	if key == "Pause" {
		return []func() error{c.protocol.Pause}, true
	}
	scan, ok := keyScan(key)
	if !ok {
		return nil, false
	}
	return []func() error{c.stroke(scan, true), c.stroke(scan, false)}, true
}

func (c *Client) stroke(scan scanCode, down bool) func() error {
	return func() error { return c.protocol.KeyScancode(scan.value, down, scan.extended) }
}

func (c *Client) sendChord(args ops.RDPInputArgs, action []func() error) ops.WriteResult {
	modifiers := []struct {
		set  bool
		name string
		key  scanCode
	}{
		{args.Ctrl, "Control", namedKeys["ControlLeft"]},
		{args.Shift, "Shift", namedKeys["ShiftLeft"]},
		{args.Alt, "Alt", namedKeys["AltLeft"]},
		{args.Meta, "Meta", namedKeys["MetaLeft"]},
	}
	var held []scanCode
	for _, modifier := range modifiers {
		if modifier.set && !strings.HasPrefix(args.Key, modifier.name) {
			held = append(held, modifier.key)
		}
	}
	steps := make([]func() error, 0, len(action)+2*len(held))
	for _, modifier := range held {
		steps = append(steps, c.stroke(modifier, true))
	}
	steps = append(steps, action...)
	for i := len(held) - 1; i >= 0; i-- {
		steps = append(steps, c.stroke(held[i], false))
	}
	return c.sendSteps(steps)
}

func (c *Client) sendText(text string) ops.WriteResult {
	if text == "" || len(text) > 16<<10 || !utf8.ValidString(text) {
		return refuse(errInputInvalid)
	}
	steps := make([]func() error, 0, len(text))
	for _, value := range strings.ReplaceAll(text, "\r\n", "\n") {
		switch value {
		case '\r', '\n':
			steps = append(steps, c.stroke(namedKeys["Enter"], true), c.stroke(namedKeys["Enter"], false))
		case '\t':
			steps = append(steps, c.stroke(namedKeys["Tab"], true), c.stroke(namedKeys["Tab"], false))
		default:
			if unicode.IsControl(value) {
				return refuse(errInputInvalid)
			}
			if value <= 0xffff {
				steps = append(steps, func() error { return c.protocol.KeyUnicode(value) })
			} else {
				first, second := utf16.EncodeRune(value)
				steps = append(steps, func() error { return c.protocol.KeyUnicode(first) },
					func() error { return c.protocol.KeyUnicode(second) })
			}
		}
	}
	return c.sendSteps(steps)
}

var mouseButtons = map[string]rdp.MouseButton{
	"left": rdp.ButtonLeft, "middle": rdp.ButtonMiddle, "right": rdp.ButtonRight,
}

func (c *Client) sendPointer(args ops.RDPInputArgs) ops.WriteResult {
	if !image.Pt(args.X, args.Y).In(c.frame.Bounds()) {
		return refuse(errInputInvalid)
	}
	x, y := uint16(args.X), uint16(args.Y)
	var result ops.WriteResult
	switch args.Kind {
	case "move":
		result = c.sendSteps([]func() error{func() error { return c.protocol.MouseMove(x, y) }})
	case "wheel":
		if args.Delta == 0 || args.Delta < -10 || args.Delta > 10 {
			return refuse(errInputInvalid)
		}
		step := int16(120)
		count := args.Delta
		if count < 0 {
			step, count = -step, -count
		}
		steps := make([]func() error, 0, count)
		for range count {
			steps = append(steps, func() error { return c.protocol.MouseWheel(x, y, step) })
		}
		result = c.sendChord(args, steps)
	default:
		button, ok := mouseButtons[args.Button]
		if !ok {
			return refuse(errInputInvalid)
		}
		if args.Kind == "up" {
			if !c.buttons[button] {
				return refuse(errInputInvalid)
			}
			result = c.sendSteps([]func() error{func() error { return c.protocol.MouseButton(button, false, x, y) }})
			if result.Outcome == ops.OutcomeDelivered {
				delete(c.buttons, button)
			}
		} else {
			if c.buttons[button] {
				return refuse(errInputInvalid)
			}
			down := func() error { return c.protocol.MouseButton(button, true, x, y) }
			if args.Kind == "down" {
				result = c.sendSteps([]func() error{down})
				if result.Outcome == ops.OutcomeDelivered {
					c.buttons[button] = true
				}
			} else {
				result = c.sendChord(args, []func() error{
					func() error { return c.protocol.MouseMove(x, y) }, down,
					func() error { return c.protocol.MouseButton(button, false, x, y) },
				})
			}
		}
	}
	if result.Outcome == ops.OutcomeDelivered {
		c.pointer = image.Pt(args.X, args.Y)
	}
	return result
}

func (c *Client) sendSteps(steps []func() error) ops.WriteResult {
	deadline := time.Now().Add(socketWriteTTL)
	c.wire.operationDeadline.Store(deadline.UnixNano())
	defer c.wire.operationDeadline.Store(0)
	for i, send := range steps {
		if !time.Now().Before(deadline) {
			if i == 0 {
				return refuse(errTimeout)
			}
			c.failure = errTimeout
			_ = c.wire.Close()
			return ops.WriteResult{Outcome: ops.OutcomePartial, Reason: ErrorCode(c.failure)}
		}
		if err := send(); err != nil {
			c.failure = networkCode(c.ctx, err, errDisconnected)
			_ = c.wire.Close()
			return uncertain(c.failure)
		}
	}
	return ops.WriteResult{Outcome: ops.OutcomeDelivered}
}
