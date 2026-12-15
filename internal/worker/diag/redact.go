package diag

import (
	"regexp"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/logx"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

var (
	// urlText is a URL inside free text; it is cut to scheme and host.
	urlText = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>]+`)
	// secretPair is a "name=value" or "name: value" whose name says it is a
	// secret; the value is masked.
	secretPair = regexp.MustCompile(`(?i)\b(password|passwd|pass|secret|token|api[_-]?key|apikey|key|code|auth|authorization|bearer|cookie|credential)s?(\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)`)
	// absPath is an absolute Unix or Windows path.
	absPath = regexp.MustCompile(`(^|[\s=:"'(\[,])(/[^/\s"'<>,;)\]][^\s"'<>,;)\]]*|[A-Za-z]:\\[^\s"'<>,;)\]]+)`)
	// longToken is a run of key-like characters long enough to be a secret
	// (a key, a token, a digest).
	longToken = regexp.MustCompile(`[A-Za-z0-9+/_=.-]{32,}`)
	// emailText is an e-mail address.
	emailText = regexp.MustCompile(`(?i)\b[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}\b`)
)

// Redact returns s as a diagnostics record may carry it: printable, at most
// proto.MaxDiagDetail characters, with every URL cut to scheme and host,
// Minion's secret formats and codes masked (logx.RedactText), secret
// name=value pairs, absolute paths, e-mail addresses and long key-like runs
// replaced by a placeholder.
func Redact(s string) string {
	if s == "" {
		return ""
	}
	s = proto.SafeText(s, 4*proto.MaxDiagDetail)
	s = logx.RedactText(s)
	s = urlText.ReplaceAllStringFunc(s, logx.SafeURL)
	s = secretPair.ReplaceAllString(s, "$1$2[redacted]")
	s = emailText.ReplaceAllString(s, "[email]")
	s = absPath.ReplaceAllString(s, "$1[path]")
	s = longToken.ReplaceAllStringFunc(s, func(t string) string {
		if strings.Contains(t, "://") {
			return t
		}
		return "[redacted]"
	})
	// SafeText may add an ellipsis of three bytes.
	return proto.SafeText(s, proto.MaxDiagDetail-3)
}

// Code returns s when it is a well-formed kind or reason code, else
// fallback.
func Code(s, fallback string) string {
	if proto.ValidDiagCode(s) {
		return s
	}
	return fallback
}
