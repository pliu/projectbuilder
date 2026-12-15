package simulated

import "regexp"

var directive = regexp.MustCompile(`\[sim:([a-z-]+)\]`)

// Directives returns the instructions to the simulated agent in a brief, such as
// "crash" for [sim:crash].
func Directives(brief string) []string {
	var out []string
	for _, m := range directive.FindAllStringSubmatch(brief, -1) {
		out = append(out, m[1])
	}
	return out
}

// WithoutDirectives returns a brief without them.
func WithoutDirectives(brief string) string {
	return directive.ReplaceAllString(brief, "")
}
