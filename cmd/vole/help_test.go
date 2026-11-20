package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHelpTableIsWellFormed walks the one table the help, the parser and the
// reference share. A flag without a description, a flag parsed but documented
// nowhere, or a group listed twice is a build-time failure rather than a
// reference that quietly stopped being true.
func TestHelpTableIsWellFormed(t *testing.T) {
	seenGroup := map[string]bool{}
	for _, g := range allGroups() {
		path := groupPath(g)
		if seenGroup[path] {
			t.Errorf("%s: the group is listed twice", path)
		}
		seenGroup[path] = true
		if len(g.Subs) == 0 && g.Banner == "" {
			t.Errorf("%s: no subcommands", path)
		}

		longs := map[string]bool{}
		shorts := map[string]bool{}
		for _, s := range g.Flags {
			if s.long == "" {
				t.Errorf("%s: a flag has no long name", path)
				continue
			}
			if longs[s.long] {
				t.Errorf("%s: --%s is in the table twice", path, s.long)
			}
			longs[s.long] = true
			if s.long != "help" && strings.TrimSpace(s.desc) == "" {
				t.Errorf("%s: --%s has no description", path, s.long)
			}
			switch {
			case s.boolean && s.arg != "":
				t.Errorf("%s: --%s is boolean but names an argument", path, s.long)
			case !s.boolean && s.arg == "":
				t.Errorf("%s: --%s takes a value but names no argument", path, s.long)
			}
			if s.short != "" {
				if shorts[s.short] {
					t.Errorf("%s: -%s is in the table twice", path, s.short)
				}
				shorts[s.short] = true
			}
		}

		names := map[string]bool{}
		used := map[string]bool{}
		for _, sub := range g.Subs {
			for _, spelling := range strings.Split(sub.Name, "|") {
				if names[spelling] {
					t.Errorf("%s: %q is documented twice", path, spelling)
				}
				names[spelling] = true
			}
			if sub.Synopsis == "" {
				t.Errorf("%s %s: no synopsis", path, sub.Name)
			}
			for _, f := range sub.Flags {
				if !longs[f] {
					t.Errorf("%s %s: documents --%s, which is not in the group's flag table", path, sub.Name, f)
				}
				used[f] = true
			}
		}
		if len(g.Subs) == 0 {
			continue
		}
		for long := range longs {
			if long != "help" && !used[long] {
				t.Errorf("%s: --%s is in the parser table but no subcommand documents it", path, long)
			}
		}
	}
}

// TestCheckAllowedFollowsTheTable drives checkAllowed for every flag of every
// subcommand: accepted where the table lists it, refused where it does not.
func TestCheckAllowedFollowsTheTable(t *testing.T) {
	for _, g := range allGroups() {
		for _, sub := range g.Subs {
			for _, spelling := range strings.Split(sub.Name, "|") {
				command := "vole " + strings.TrimSpace(groupPath(g)+" "+spelling)
				if _, ok := documentedFlags(command); !ok {
					t.Fatalf("%s is not in the table", command)
				}
				listed := map[string]bool{}
				for _, f := range sub.Flags {
					listed[f] = true
				}
				for _, s := range g.Flags {
					f := &flags{vals: map[string][]string{}, bools: map[string]bool{}}
					if s.boolean {
						f.bools[s.long] = true
					} else {
						f.vals[s.long] = []string{"x"}
					}
					err := f.checkAllowed(command)
					switch {
					case listed[s.long] && err != nil:
						t.Errorf("%s should accept --%s: %v", command, s.long, err)
					case !listed[s.long] && err == nil:
						t.Errorf("%s should refuse --%s", command, s.long)
					}
				}
			}
		}
	}
}

// TestReferenceIsCurrent keeps docs/cli.md honest between verify runs: it is
// generated from this table, so a stale copy is a help change nobody regenerated.
func TestReferenceIsCurrent(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "cli.md")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the generated reference: %v", err)
	}
	if got := renderMarkdown(); got != string(want) {
		t.Errorf("docs/cli.md is stale; regenerate it with:\n  vole help --markdown > docs/cli.md")
	}
}

// TestGuideReferenceIsCurrent does the same for docs/agents.md: it is generated
// from the prose `vole guide` prints, so a rule edited in one place and not the
// other is a page nobody regenerated.
func TestGuideReferenceIsCurrent(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "agents.md")
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the generated page: %v", err)
	}
	if got := renderGuideMarkdown(); got != string(want) {
		t.Errorf("docs/agents.md is stale; regenerate it with:\n  vole guide --markdown > docs/agents.md")
	}
}

// TestUsageListsEveryCommand is the drift the generated summary fixes: `vole
// help` used to omit run list, show and logs entirely.
func TestUsageListsEveryCommand(t *testing.T) {
	usage := renderUsage()
	for _, g := range allGroups() {
		if g.Parent != "" {
			continue
		}
		for _, sub := range g.Subs {
			if !strings.Contains(usage, sub.Synopsis) {
				t.Errorf("vole help does not list %q", sub.Synopsis)
			}
		}
	}
}
