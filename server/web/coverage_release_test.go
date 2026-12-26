package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"rodent.software/vole/forge/channel"
)

func TestReleasePagesAndActions(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	if err := m.Git().WriteAnnotatedTag("v1.0.0", head, "Release notes\n", "alice", false); err != nil {
		t.Fatal(err)
	}
	if err := m.Git().UpdateRef("refs/tags/light", head); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	if rw := f.do(t, "", f.web.Releases, "GET", "/demo/releases", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("Releases = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.ReleaseView, "GET", "/demo/releases/v1.0.0", nil, map[string]string{"name": "demo", "tag": "v1.0.0"}); rw.Code != http.StatusOK {
		t.Fatalf("ReleaseView = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.ReleaseView, "GET", "/demo/releases/missing", nil, map[string]string{"name": "demo", "tag": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ReleaseView missing = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.ReleaseView, "GET", "/demo/releases/light", nil, map[string]string{"name": "demo", "tag": "light"}); rw.Code != http.StatusOK {
		t.Fatalf("ReleaseView light = %d: %s", rw.Code, rw.Body)
	}
	for _, tc := range []struct {
		name   string
		path   string
		hx     bool
		status int
	}{
		{"tar", "/demo/releases/v1.0.0.tar", false, http.StatusOK},
		{"tar gz", "/demo/releases/v1.0.0.tar.gz", false, http.StatusOK},
	} {
		rw := f.do(t, "", f.web.ReleaseTar, "GET", tc.path, nil, map[string]string{"name": "demo", "tag": "v1.0.0"})
		if tc.name == "tar gz" {
			rw = f.do(t, "", f.web.ReleaseTarGz, "GET", tc.path, nil, map[string]string{"name": "demo", "tag": "v1.0.0"})
		}
		if rw.Code != tc.status {
			t.Errorf("%s = %d: %s", tc.name, rw.Code, rw.Body)
		}
	}
	if rw := f.do(t, "", f.web.ReleaseTar, "GET", "/demo/releases/missing.tar", nil, map[string]string{"name": "demo", "tag": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ReleaseTar missing = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.ReleaseArtifact, "GET", "/demo/releases/v1.0.0/file.bin", nil, map[string]string{"name": "demo", "tag": "v1.0.0", "path": "file.bin"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ReleaseArtifact no LFS = %d", rw.Code)
	}

	// New release form and create validation.
	if rw := f.do(t, "alice", f.web.ReleaseNewPage, "GET", "/demo/releases/new", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("ReleaseNewPage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "bob", f.web.ReleaseNewPage, "GET", "/demo/releases/new", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ReleaseNewPage bob = %d", rw.Code)
	}
	for name, form := range map[string]url.Values{
		"reserved":   {"tag": {"new"}, "target": {"main"}, "notes": {"notes"}},
		"bad tag":    {"tag": {"bad tag"}, "target": {"main"}, "notes": {"notes"}},
		"no notes":   {"tag": {"v2.0.0"}, "target": {"main"}, "notes": {" "}},
		"bad target": {"tag": {"v2.0.0"}, "target": {"missing"}, "notes": {"notes"}},
		"exists":     {"tag": {"v1.0.0"}, "target": {"main"}, "notes": {"notes"}},
	} {
		if rw := f.do(t, "alice", f.web.CreateRelease, "POST", "/demo/releases", form, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
			t.Errorf("CreateRelease %s = %d, want 400", name, rw.Code)
		}
	}
	if rw := f.do(t, "alice", f.web.CreateRelease, "POST", "/demo/releases", url.Values{"tag": {"v2.0.0"}, "target": {"main"}, "notes": {"Second release"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("CreateRelease = %d: %s", rw.Code, rw.Body)
	}
	if _, err := m.Git().Tag("v2.0.0"); err != nil {
		t.Fatalf("created tag missing: %v", err)
	}

	// Edit page and update.
	if rw := f.do(t, "alice", f.web.ReleaseEditPage, "GET", "/demo/releases/edit?tag=v1.0.0", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("ReleaseEditPage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.ReleaseEditPage, "GET", "/demo/releases/edit?tag=missing", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ReleaseEditPage missing = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.ReleaseEditPage, "GET", "/demo/releases/edit?tag=light", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("ReleaseEditPage light = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.UpdateRelease, "POST", "/demo/releases/edit", url.Values{"tag": {"missing"}, "notes": {"x"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
		t.Fatalf("UpdateRelease missing = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.UpdateRelease, "POST", "/demo/releases/edit", url.Values{"tag": {"light"}, "notes": {"x"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("UpdateRelease light = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.UpdateRelease, "POST", "/demo/releases/edit", url.Values{"tag": {"v1.0.0"}, "notes": {" "}}, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("UpdateRelease empty notes = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.UpdateRelease, "POST", "/demo/releases/edit", url.Values{"tag": {"v1.0.0"}, "notes": {"Updated release notes"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("UpdateRelease = %d: %s", rw.Code, rw.Body)
	}

	// Attach page guards and delete guards.
	if rw := f.do(t, "alice", f.web.ReleaseAttachPage, "GET", "/demo/releases/v1.0.0/attach", nil, map[string]string{"name": "demo", "tag": "v1.0.0"}); rw.Code != http.StatusOK {
		t.Fatalf("ReleaseAttachPage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.ReleaseAttachPage, "GET", "/demo/releases/light/attach", nil, map[string]string{"name": "demo", "tag": "light"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("ReleaseAttachPage light = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.ReleaseAttachPage, "GET", "/demo/releases/missing/attach", nil, map[string]string{"name": "demo", "tag": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ReleaseAttachPage missing = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.DeleteReleaseFile, "POST", "/demo/releases/missing/files/delete", url.Values{"path": {"x"}}, map[string]string{"name": "demo", "tag": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("DeleteReleaseFile missing tag = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.DeleteReleaseFile, "POST", "/demo/releases/light/files/delete", url.Values{"path": {"x"}}, map[string]string{"name": "demo", "tag": "light"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("DeleteReleaseFile light = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.DeleteReleaseFile, "POST", "/demo/releases/v1.0.0/files/delete", url.Values{"path": {"../bad"}}, map[string]string{"name": "demo", "tag": "v1.0.0"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("DeleteReleaseFile bad path = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.DeleteReleaseFile, "POST", "/demo/releases/v1.0.0/files/delete", url.Values{"path": {"file.bin"}}, map[string]string{"name": "demo", "tag": "v1.0.0"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("DeleteReleaseFile missing file = %d", rw.Code)
	}
}

func TestChannelsPagesAndWrites(t *testing.T) {
	t.Parallel()
	f := adminWebFixture(t)
	m, err := f.web.Repos.Open("demo")
	if err != nil {
		t.Fatal(err)
	}
	head := seedCommit(t, f, m)
	if err := m.Git().WriteAnnotatedTag("v1.0.0", head, "Release notes\n", "alice", false); err != nil {
		t.Fatal(err)
	}
	if err := m.Git().UpdateRef("refs/tags/light", head); err != nil {
		t.Fatal(err)
	}
	if err := f.web.Index.IndexRepo(m); err != nil {
		t.Fatal(err)
	}
	store, err := channel.Open(f.users)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	f.web.ChannelStore = store

	if rw := f.do(t, "alice", f.web.ChannelNewPage, "GET", "/demo/channels/new", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("ChannelNewPage = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "bob", f.web.ChannelNewPage, "GET", "/demo/channels/new", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ChannelNewPage bob = %d", rw.Code)
	}
	for name, form := range map[string]url.Values{
		"bad name":    {"channel": {"Bad Name"}, "tag": {"v1.0.0"}},
		"missing tag": {"channel": {"stable"}, "tag": {"missing"}},
		"lightweight": {"channel": {"stable"}, "tag": {"light"}},
		"long desc":   {"channel": {"stable"}, "tag": {"v1.0.0"}, "description": {strings.Repeat("x", channel.MaxDescription+1)}},
	} {
		if rw := f.do(t, "alice", f.web.SetChannel, "POST", "/demo/channels", form, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
			t.Errorf("SetChannel %s = %d, want 400", name, rw.Code)
		}
	}
	if rw := f.do(t, "alice", f.web.SetChannel, "POST", "/demo/channels", url.Values{
		"channel": {"stable"}, "tag": {"v1.0.0"}, "description": {"Stable channel"},
	}, map[string]string{"name": "demo"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("SetChannel = %d: %s", rw.Code, rw.Body)
	}
	ch, ok, err := store.Get(m.ID, "stable")
	if err != nil || !ok || ch.Release != "v1.0.0" || ch.Description != "Stable channel" {
		t.Fatalf("stored channel = %+v, ok=%v, err=%v", ch, ok, err)
	}
	if rw := f.do(t, "alice", f.web.ChannelEditPage, "GET", "/demo/channels/edit?channel=stable", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK {
		t.Fatalf("ChannelEditPage = %d: %s", rw.Code, rw.Body)
	}
	for _, target := range []string{"/demo/channels/edit?channel=bad%20name", "/demo/channels/edit?channel=missing"} {
		if rw := f.do(t, "alice", f.web.ChannelEditPage, "GET", target, nil, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
			t.Errorf("ChannelEditPage %s = %d", target, rw.Code)
		}
	}
	if rw := f.do(t, "", f.web.Releases, "GET", "/demo/releases", nil, map[string]string{"name": "demo"}); rw.Code != http.StatusOK || !strings.Contains(rw.Body.String(), "stable") {
		t.Fatalf("Releases with channel = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.ReleaseView, "GET", "/demo/releases/v1.0.0", nil, map[string]string{"name": "demo", "tag": "v1.0.0"}); rw.Code != http.StatusOK {
		t.Fatalf("ReleaseView with channel = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.UpdateRelease, "POST", "/demo/releases/edit", url.Values{"tag": {"v1.0.0"}, "notes": {"changed"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusBadRequest {
		t.Fatalf("UpdateRelease frozen = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.ReleaseAttachPage, "GET", "/demo/releases/v1.0.0/attach", nil, map[string]string{"name": "demo", "tag": "v1.0.0"}); rw.Code != http.StatusConflict {
		t.Fatalf("ReleaseAttachPage frozen = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.ChannelView, "GET", "/demo/c/stable", nil, map[string]string{"name": "demo", "channel": "stable"}); rw.Code != http.StatusFound {
		t.Fatalf("ChannelView = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "", f.web.ChannelView, "GET", "/demo/c/missing", nil, map[string]string{"name": "demo", "channel": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ChannelView missing = %d", rw.Code)
	}
	if rw := f.do(t, "", f.web.ChannelFile, "GET", "/demo/c/stable/file.bin", nil, map[string]string{"name": "demo", "channel": "stable", "path": "file.bin"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ChannelFile no artifact = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.ClearChannel, "POST", "/demo/channels/clear", url.Values{}, map[string]string{"name": "demo", "channel": "stable"}); rw.Code != http.StatusSeeOther {
		t.Fatalf("ClearChannel = %d: %s", rw.Code, rw.Body)
	}
	if rw := f.do(t, "alice", f.web.ClearChannel, "POST", "/demo/channels/clear", url.Values{}, map[string]string{"name": "demo", "channel": "missing"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ClearChannel missing = %d", rw.Code)
	}
	if rw := f.do(t, "alice", f.web.ClearChannel, "POST", "/demo/channels/clear", url.Values{}, map[string]string{"name": "demo", "channel": "bad name"}); rw.Code != http.StatusNotFound {
		t.Fatalf("ClearChannel bad name = %d", rw.Code)
	}
	if rw := f.do(t, "bob", f.web.SetChannel, "POST", "/demo/channels", url.Values{"channel": {"x"}, "tag": {"v1.0.0"}}, map[string]string{"name": "demo"}); rw.Code != http.StatusNotFound {
		t.Fatalf("SetChannel bob = %d", rw.Code)
	}
}
