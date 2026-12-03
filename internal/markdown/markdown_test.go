package markdown

import "testing"

func TestMarkdown(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{OneLine(" a\n b\t c "), "a b c"},
		{Shorten("äöü", 3), "äöü"},
		{Shorten("äöüß", 3), "äö…"},
		{Shorten("a bcd", 3), "a…"},
		{Quote("\na\r\n\r\n # b \rc\n"), "> a\n>\n>  # b \n> c"},
		{Escape("<!-- *a* [b](c) `d` \\ #1"), "\\<\\!-- \\*a\\* \\[b\\](c) \\`d\\` \\\\ \\#1"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}
