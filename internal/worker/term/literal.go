package term

import (
	"regexp"
	"strings"
)

// A command line typed into a user's shell is built from literal words
// only. Both the line's author (the maintenance planner) and the terminal
// host check it with the same functions, so a line is refused before any
// key is sent, never half way.

// bareWord is typed without quotes: no character any of sh, bash or zsh
// treats specially, no "=" (an assignment under bash "set -k", "=cmd"
// expansion under zsh) and no leading "~" (the set has none).
var bareWord = regexp.MustCompile(`^[A-Za-z0-9._/:@+,-]+$`)

// quotedWord is typed inside single quotes: it may hold "=", double quotes
// and braces (inline JSON such as {"ultracode":true}) besides the bare set,
// never a single quote, backslash, "$", backtick, "!", space or control
// character.
var quotedWord = regexp.MustCompile(`^[A-Za-z0-9._/:@+,="{}-]+$`)

// LiteralWord returns how word is typed so that every shell passes it
// unchanged, or false when it cannot be typed. An empty word or one of
// double quotes only is refused.
func LiteralWord(word string) (string, bool) {
	switch {
	case bareWord.MatchString(word):
		return word, true
	case quotedWord.MatchString(word) && strings.Trim(word, `"`) != "":
		return "'" + word + "'", true
	}
	return "", false
}

// LiteralLine joins words with single spaces, each typed by LiteralWord.
func LiteralLine(words []string) (string, bool) {
	out := make([]string, len(words))
	for i, w := range words {
		typed, ok := LiteralWord(w)
		if !ok {
			return "", false
		}
		out[i] = typed
	}
	return strings.Join(out, " "), len(words) > 0
}

// profileAssignment is a variable assignment typed before a command: only
// the ones that name a profile or an installation, with a bare value.
var profileAssignment = regexp.MustCompile(`^(?:HOME|XDG_DATA_HOME|CLAUDE_CONFIG_DIR)=[A-Za-z0-9._/:@+,-]+$`)

// ProfileAssignments joins such assignments for the front of a line. Unlike
// env they leave the lookup of the command to the shell, so an alias or a
// function still counts. False when one cannot be typed that way.
func ProfileAssignments(words []string) (string, bool) {
	for _, w := range words {
		if !profileAssignment.MatchString(w) {
			return "", false
		}
	}
	return strings.Join(words, " "), len(words) > 0
}

// LiteralLineValid reports whether line is exactly what LiteralLine
// produces for some words, or ProfileAssignments before such a line.
func LiteralLineValid(line string) bool {
	for {
		first, rest, more := strings.Cut(line, " ")
		if !more || !profileAssignment.MatchString(first) {
			break
		}
		line = rest
	}
	if line == "" {
		return false
	}
	for typed := range strings.SplitSeq(line, " ") {
		word := typed
		if inner, ok := strings.CutPrefix(typed, "'"); ok {
			if word, ok = strings.CutSuffix(inner, "'"); !ok {
				return false
			}
		}
		if again, ok := LiteralWord(word); !ok || again != typed {
			return false
		}
	}
	return true
}
