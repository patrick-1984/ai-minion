package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/ops"
)

func rdpLongHelp(op ops.Op) string {
	help := op.Summary + "\n\nThe local enrolled Worker forwards this operation to its Hub. The desktop owner must grant that Worker access. Use rdp_list to find desktops available to this Worker.\n"
	switch op.Name {
	case ops.OpRDPInput, ops.OpRDPClipboardSet:
		help += "\nUse --text - to read the exact Unicode text from standard input.\n"
	case ops.OpRDPClipboardGet:
		help += "\nThe clipboard is printed as safe JSON. Use --output PATH to write exact text to a new private file.\n"
	case ops.OpRDPObserve:
		help += "\nUse --image-file PATH to save pixels in a new private file and print only the observation metadata.\n"
	}
	if op.Write {
		help += "\nExit status 0 means delivered, 3 means nothing was sent, and 4 means a partial or unknown result. Observe the desktop before sending another operation after an unknown result.\n"
	}
	return help
}

func addRDPFlags(cmd *cobra.Command, op string) {
	switch op {
	case ops.OpRDPInput, ops.OpRDPClipboardSet:
		cmd.Flags().Lookup("text").Usage = `pass "-" to read Unicode text from standard input, including line breaks`
	case ops.OpRDPClipboardGet:
		cmd.Flags().String("output", "", "write clipboard text to a new private `file`")
	case ops.OpRDPObserve:
		cmd.Flags().String("image-file", "", "save the image to a new private `file` and print observation metadata")
	}
}

func checkRDPFlags(cmd *cobra.Command, op string) error {
	fs := cmd.Flags()
	switch op {
	case ops.OpRDPInput, ops.OpRDPClipboardSet:
		if fs.Changed("text") {
			value, _ := fs.GetString("text")
			if value != stdinToken {
				return usagef("pass --text - and give the text on standard input")
			}
		} else if op == ops.OpRDPClipboardSet {
			return usagef("pass --text - and give the text on standard input")
		}
	case ops.OpRDPClipboardGet:
		return validRDPOutput(cmd, "output")
	case ops.OpRDPObserve:
		return validRDPOutput(cmd, "image-file")
	}
	return nil
}

func collectRDPText(ctx context.Context, op string, stdin *stdinOnce) (json.RawMessage, error) {
	text, err := stdin.read(ctx, "text")
	if err != nil {
		return nil, err
	}
	limit := ops.RDPMaxTextBytes
	if op == ops.OpRDPClipboardSet {
		limit = ops.RDPMaxClipboardBytes
	}
	if len(text) > limit || !utf8.ValidString(text) {
		return nil, usagef("--text requires valid Unicode text up to %d bytes", limit)
	}
	return json.Marshal(text)
}

func validRDPOutput(cmd *cobra.Command, flag string) error {
	if !cmd.Flags().Changed(flag) {
		return nil
	}
	path, _ := cmd.Flags().GetString(flag)
	if path == "" || path == "-" {
		return usagef("--%s requires a new file path", flag)
	}
	return nil
}

func outputRDP(cmd *cobra.Command, out printer, op string, raw json.RawMessage) (bool, error) {
	switch op {
	case ops.OpRDPClipboardGet:
		var value struct{ Text *string }
		if err := json.Unmarshal(raw, &value); err != nil || value.Text == nil || len(*value.Text) > ops.RDPMaxClipboardBytes {
			return true, errors.New("the Hub returned an invalid clipboard response")
		}
		if path, _ := cmd.Flags().GetString("output"); path != "" {
			return true, writeRDPPrivateFile(path, []byte(*value.Text))
		}
		safe, err := rdpClipboardJSON(*value.Text)
		if err != nil {
			return true, err
		}
		return true, out.compact(safe)
	case ops.OpRDPObserve:
		path, _ := cmd.Flags().GetString("image-file")
		if path == "" {
			return false, nil
		}
		var result ops.RDPObserveResult
		if err := json.Unmarshal(raw, &result); err != nil {
			return true, errors.New("the Hub returned an invalid desktop observation")
		}
		if result.Image != "" {
			if result.Format != "png" && result.Format != "jpeg" || len(result.Image) > base64.StdEncoding.EncodedLen(ops.RDPMaxImageBytes) {
				return true, errors.New("the Hub returned an unsupported desktop image")
			}
			data, err := base64.StdEncoding.Strict().DecodeString(result.Image)
			if err != nil || len(data) == 0 || len(data) > ops.RDPMaxImageBytes {
				return true, errors.New("the Hub returned an invalid desktop image")
			}
			if err := writeRDPPrivateFile(path, data); err != nil {
				return true, err
			}
		}
		result.Image = ""
		metadata, err := json.Marshal(result)
		if err != nil {
			return true, err
		}
		return true, out.compact(metadata)
	}
	return false, nil
}

// rdpClipboardJSON also escapes terminal controls outside JSON's ASCII control
// range. Clipboard bytes can be recovered by decoding the JSON.
func rdpClipboardJSON(text string) ([]byte, error) {
	if !utf8.ValidString(text) {
		return nil, errors.New("the Hub returned invalid Unicode clipboard text")
	}
	encoded, err := json.Marshal(ops.RDPClipboardResult{Text: text})
	if err != nil {
		return nil, err
	}
	var safe strings.Builder
	safe.Grow(len(encoded))
	for _, r := range string(encoded) {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			if r > 0xffff {
				x, y := utf16.EncodeRune(r)
				fmt.Fprintf(&safe, "\\u%04x\\u%04x", x, y)
			} else {
				fmt.Fprintf(&safe, "\\u%04x", r)
			}
		} else {
			safe.WriteRune(r)
		}
	}
	return []byte(safe.String()), nil
}

func writeRDPPrivateFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create output file: %w", err)
	}
	n, writeErr := file.Write(data)
	if writeErr == nil && n != len(data) {
		writeErr = io.ErrShortWrite
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("write output file: %w", err)
	}
	return nil
}
