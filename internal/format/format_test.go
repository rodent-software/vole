package format

import "testing"

func TestNamesJoinsLikeASentence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{"stable"}, "stable"},
		{[]string{"stable", "beta"}, "stable and beta"},
		{[]string{"stable", "beta", "nightly"}, "stable, beta and nightly"},
	}
	for _, c := range cases {
		if got := Names(c.in); got != c.want {
			t.Fatalf("Names(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}
