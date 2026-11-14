package index

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/metadata"
)

func TestEnsureIndexesChannels(t *testing.T) {
	t.Parallel()
	s, m, g := incrementalRepo(t)
	at := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	ch := &metadata.Channel{
		Name:          "stable",
		Release:       "v1.0.0",
		ReleaseObject: strings.Repeat("a", 40),
		UpdatedBy:     "keenan",
		UpdatedAt:     at,
		Description:   "Recommended for production.",
	}
	if err := metadata.WriteChannel(g, metadata.Ref, ch, "channel: stable", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	list, err := s.Channels(m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "stable" || list[0].Release != "v1.0.0" ||
		list[0].Description != ch.Description || !list[0].UpdatedAt.Equal(at) {
		t.Fatalf("channels = %+v", list)
	}
	got, ok, err := s.Channel(m.ID, "stable")
	if err != nil || !ok || got.ReleaseObject != ch.ReleaseObject {
		t.Fatalf("Channel = %+v, %v, %v", got, ok, err)
	}
	if _, ok, err := s.Channel(m.ID, "missing"); err != nil || ok {
		t.Fatalf("missing channel = %v, %v", ok, err)
	}
	names, err := s.ChannelsForTag(m.ID, "v1.0.0")
	if err != nil || len(names) != 1 || names[0] != "stable" {
		t.Fatalf("ChannelsForTag = %v, %v", names, err)
	}

	// Moving the pointer is an incremental refresh: the channel table is replaced
	// from the new tree, not appended to.
	ch.Release = "v2.0.0"
	ch.ReleaseObject = strings.Repeat("b", 40)
	if err := metadata.WriteChannel(g, metadata.Ref, ch, "channel: stable -> v2.0.0", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if names, _ := s.ChannelsForTag(m.ID, "v1.0.0"); len(names) != 0 {
		t.Fatalf("old tag still has channels: %v", names)
	}
	if names, _ := s.ChannelsForTag(m.ID, "v2.0.0"); len(names) != 1 || names[0] != "stable" {
		t.Fatalf("new tag channels = %v", names)
	}

	if err := metadata.DeleteChannel(g, metadata.Ref, "stable", "channel: clear stable", "keenan"); err != nil {
		t.Fatal(err)
	}
	if err := s.Ensure(m); err != nil {
		t.Fatal(err)
	}
	if list, err := s.Channels(m.ID); err != nil || len(list) != 0 {
		t.Fatalf("after clear = %+v, %v", list, err)
	}
}
