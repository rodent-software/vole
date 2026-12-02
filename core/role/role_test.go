package role

import "testing"

func TestParseAndOrder(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]Role{
		"":              None,
		"none":          None,
		"reader":        Read,
		"read":          Read,
		"contrib":       Contribute,
		"contributor":   Contribute,
		"contribute":    Contribute,
		"runner":        Runner,
		"write":         Maintain,
		"maintainer":    Maintain,
		"maintain":      Maintain,
		"owner":         Admin,
		"admin":         Admin,
		"administrator": Admin,
	} {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := Parse("wizard"); err == nil {
		t.Fatal("Parse accepted an unknown role")
	}
	if !Admin.AtLeast(Maintain) || !Maintain.AtLeast(Runner) || !Runner.AtLeast(Contribute) ||
		Contribute.AtLeast(Runner) || !Maintain.AtLeast(Maintain) {
		t.Fatal("role ordering is not minimum-role ordering")
	}
}
