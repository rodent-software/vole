package metadata

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/core/git"
)

func putChannelFile(t *testing.T, g *git.Repo, path, raw string) {
	t.Helper()
	if _, err := git.CommitFiles(g, Ref, func(files map[string][]byte) error {
		files[path] = []byte(raw)
		return nil
	}, "channel hand edit", "keenan"); err != nil {
		t.Fatal(err)
	}
}

func channelFile(tag, object, by, at, body string) string {
	return "---\nrelease: " + tag + "\nrelease_object: " + object +
		"\nupdated_by: " + by + "\nupdated_at: " + at + "\n---\n" + body
}

func TestValidChannelName(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"stable", "latest", "beta", "lts-2026", "a"} {
		if err := ValidChannelName(ok); err != nil {
			t.Errorf("ValidChannelName(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Stable", "-stable", "stable/", "stable.md", "a b", strings.Repeat("a", 33), ".", ".."} {
		if err := ValidChannelName(bad); err == nil {
			t.Errorf("ValidChannelName(%q) = nil", bad)
		}
	}
}

func TestChannelRoundTrip(t *testing.T) {
	t.Parallel()
	g := writeRepo(t)
	obj := strings.Repeat("a", 40)
	at := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	ch := &Channel{
		Name:          "stable",
		Release:       "v1.0.0",
		ReleaseObject: obj,
		UpdatedBy:     "keenan",
		UpdatedAt:     at,
		Description:   "Recommended for production.",
	}
	if err := WriteChannel(g, Ref, ch, "channel: stable", "keenan"); err != nil {
		t.Fatal(err)
	}
	list, err := LoadChannelsAt(g, Ref)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("channels = %+v, want one", list)
	}
	got := list[0]
	if got.Name != ch.Name || got.Release != ch.Release || got.ReleaseObject != obj ||
		got.UpdatedBy != ch.UpdatedBy || !got.UpdatedAt.Equal(at) || got.Description != ch.Description {
		t.Fatalf("round trip = %+v, want %+v", got, ch)
	}
	if problems := ChannelProblems(g, Ref); len(problems) != 0 {
		t.Fatalf("ChannelProblems = %v", problems)
	}
	if problems := ValidateIssues(g, Ref); len(problems) != 0 {
		t.Fatalf("ValidateIssues = %v", problems)
	}

	if err := DeleteChannel(g, Ref, "stable", "channel: clear stable", "keenan"); err != nil {
		t.Fatal(err)
	}
	list, err = LoadChannelsAt(g, Ref)
	if err != nil || len(list) != 0 {
		t.Fatalf("after clear = %+v, %v", list, err)
	}
}

func TestChannelProblems(t *testing.T) {
	t.Parallel()
	g := writeRepo(t)
	obj := strings.Repeat("b", 40)
	at := "2026-11-14T12:00:00Z"
	putChannelFile(t, g, "channels/stable.md", channelFile("v1.0.0", obj, "keenan", at, "Stable.\n"))
	if problems := ChannelProblems(g, Ref); len(problems) != 0 {
		t.Fatalf("a valid channel was refused: %v", problems)
	}

	putChannelFile(t, g, "channels/Upper.md", channelFile("v1.0.0", obj, "keenan", at, ""))
	putChannelFile(t, g, "channels/nested/stable.md", channelFile("v1.0.0", obj, "keenan", at, ""))
	putChannelFile(t, g, "channels/bad.md", "---\nrelease: v1.0.0\n---\n")
	problems := ChannelProblems(g, Ref)
	if len(problems) != 3 {
		t.Fatalf("ChannelProblems = %v, want three problems", problems)
	}
	for _, p := range problems {
		if !strings.Contains(p, "channels/") {
			t.Errorf("problem does not name its file: %q", p)
		}
	}
}

func TestChannelNameFromPath(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"channels/stable.md":   "stable",
		"channels/lts-2026.md": "lts-2026",
	} {
		got, ok := ChannelNameFromPath(path)
		if !ok || got != want {
			t.Errorf("ChannelNameFromPath(%q) = %q, %v", path, got, ok)
		}
	}
	for _, path := range []string{
		"channels/Stable.md", "channels/stable.txt", "channels/nested/stable.md",
		"channels/.md", "releases/v1/file",
	} {
		if name, ok := ChannelNameFromPath(path); ok {
			t.Errorf("ChannelNameFromPath(%q) = %q, true", path, name)
		}
	}
}
