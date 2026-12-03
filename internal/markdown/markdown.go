// Package markdown puts text of unknown content into Markdown documents.
package markdown

import (
	"regexp"
	"strings"
)

// OneLine replaces line breaks and other white space with single spaces.
func OneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Shorten limits text to n characters.
func Shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// Quote returns text as a quotation, so that it can't be mistaken for, or
// affect, the text around it.
func Quote(s string) string {
	lines := strings.Split(strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)), "\n")
	for i, line := range lines {
		if lines[i] = ">"; line != "" {
			lines[i] = "> " + line // with trailing spaces, which can be a line break
		}
	}
	return strings.Join(lines, "\n")
}

var syntax = regexp.MustCompile("[\\\\`*_~<>&|#!\\[\\]]")

// Escape returns text that is displayed literally within a line.
func Escape(s string) string { return syntax.ReplaceAllString(s, `\$0`) }
