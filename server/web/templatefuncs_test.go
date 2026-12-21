package web

import "testing"

func TestShortenMiddle(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in         string
		head, tail int
		want       string
	}{
		{"short", 3, 2, "short"},
		{"SHA256:abcdefghijklmnop", 15, 4, "SHA256:abcdefgh…mnop"},
		{"abcdefghij", 4, 0, "abcd…"},
		{"abcdefghij", 0, 4, "…ghij"},
		{"abcdefghij", 0, 0, "abcdefghij"},
		{"abcdefghij", -1, 4, "…ghij"},
	}
	for _, c := range cases {
		if got := shortenMiddle(c.in, c.head, c.tail); got != c.want {
			t.Errorf("shortenMiddle(%q, %d, %d) = %q, want %q", c.in, c.head, c.tail, got, c.want)
		}
	}
}
