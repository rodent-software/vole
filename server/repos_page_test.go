package server_test

// The repository directory, its search and paging, and the home page's short
// list with admin pins.

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"rodent.software/vole/forge/repo"
)

func TestTopNavOrdersReposUsersActivityAdmin(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.publish(f.repo)
	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	_, cookie := f.browserSession(t, f.ownerID)
	_, body := f.browserGet(t, "/", cookie)
	order := []string{`href="/-/repos"`, `href="/-/u"`, `href="/-/activity"`, `href="/-/admin"`}
	last := -1
	for _, link := range order {
		i := strings.Index(body, link)
		if i < 0 {
			t.Fatalf("top nav is missing %q:\n%s", link, body)
		}
		if i < last {
			t.Fatalf("top nav is out of order at %q:\n%s", link, body)
		}
		last = i
	}
	if !strings.Contains(body, `href="/-/repos"`) || !strings.Contains(body, `class="topnav"`) {
		t.Fatalf("missing repos nav:\n%s", body)
	}

	_, body = f.browserGet(t, "/-/repos", cookie)
	if !strings.Contains(body, `class="active" href="/-/repos"`) {
		t.Fatalf("/-/repos does not mark Repos current:\n%s", body)
	}
}

func TestReposPageIsSearchableAndPaginated(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	for i := 0; i < 27; i++ {
		name := fmt.Sprintf("repo-%02d", i)
		m, err := f.srv.Repos.Create(name, repo.CreateOptions{Owner: f.ownerID, Visibility: repo.Public})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.srv.Index.Upsert(m); err != nil {
			t.Fatal(err)
		}
	}
	_, cookie := f.browserSession(t, f.ownerID)

	_, body := f.browserGet(t, "/-/repos", cookie)
	if !strings.Contains(body, `name="q"`) || !strings.Contains(body, "Search repositories") {
		t.Fatalf("repositories page has no search box:\n%s", body)
	}
	if n := strings.Count(body, `class="repo-card"`); n != 25 {
		t.Fatalf("page one shows %d repository cards, want 25", n)
	}
	if !strings.Contains(body, "Showing 1–25 of 28") || !strings.Contains(body, "page=2") {
		t.Fatalf("repositories page has no pager:\n%s", body)
	}
	_, body = f.browserGet(t, "/-/repos?page=2", cookie)
	if n := strings.Count(body, `class="repo-card"`); n != 3 {
		t.Fatalf("page two shows %d repository cards, want 3", n)
	}

	_, body = f.browserGet(t, "/-/repos?q=repo-07", cookie)
	if !strings.Contains(body, `href="/repo-07"`) || strings.Contains(body, `href="/repo-08"`) {
		t.Fatalf("repositories search did not narrow to repo-07:\n%s", body)
	}
	_, body = f.browserGet(t, "/-/repos?q=nomatch", cookie)
	if !strings.Contains(body, "No repositories match") {
		t.Fatalf("empty repository search state is missing:\n%s", body)
	}
}

func TestHomeTruncatesReposAndPinsFromAdmin(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	for i := 0; i < 12; i++ {
		name := fmt.Sprintf("pub-%02d", i)
		m, err := f.srv.Repos.Create(name, repo.CreateOptions{Owner: f.ownerID, Visibility: repo.Public})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.srv.Index.Upsert(m); err != nil {
			t.Fatal(err)
		}
	}
	_, body := f.get("/")
	if n := strings.Count(body, `class="repo-card home-repo-card"`); n != 10 {
		t.Fatalf("home shows %d repository cards, want 10", n)
	}
	if !strings.Contains(body, `href="/-/repos">all repos</a>`) {
		t.Fatalf("home has no all repos link:\n%s", body)
	}

	if _, err := f.srv.Identity.SetAdmin(f.ownerID, true, "test"); err != nil {
		t.Fatal(err)
	}
	sess, cookie := f.browserSession(t, f.ownerID)
	pinned := "pub-00"
	resp, _ := f.browserPost(t, "/-/repos/"+pinned+"/pin", cookie, url.Values{
		"csrf": {sess.CSRF}, "next": {"/"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("pin = %d", resp.StatusCode)
	}
	_, body = f.browserGet(t, "/", cookie)
	// The pinned card is included even though it is past the truncation point,
	// and it sorts before the unpinned cards.
	if !strings.Contains(body, `href="/`+pinned+`"`) || !strings.Contains(body, `repo-pinned`) {
		t.Fatalf("pinned repository is not on the home page:\n%s", body)
	}
	if !strings.Contains(body, `class="secondary compact repo-pin-toggle repo-pinned" title="Unpin from the home page" aria-label="Unpin from the home page"`) {
		t.Fatalf("pinned home card has no compact icon-only unpin control:\n%s", body)
	}
	if strings.Contains(body, `class="chip repo-pinned"`) {
		t.Fatalf("pinned home card repeats the pinned state as a chip:\n%s", body)
	}
	pinControl := strings.Index(body, `repo-pin-toggle`)
	cardFoot := strings.Index(body, `class="repo-card-foot"`)
	if pinControl < 0 || cardFoot < 0 || pinControl > cardFoot {
		t.Fatalf("pin control is not in the card header:\n%s", body)
	}
	pinIdx := strings.Index(body, `href="/`+pinned+`"`)
	firstCard := strings.Index(body, `class="repo-card home-repo-card"`)
	if pinIdx < firstCard || pinIdx > firstCard+500 {
		t.Fatalf("pinned repository is not first on the home page (card=%d pin=%d):\n%s", firstCard, pinIdx, body)
	}

	resp, _ = f.browserPost(t, "/-/repos/"+pinned+"/unpin", cookie, url.Values{
		"csrf": {sess.CSRF}, "next": {"/"},
	})
	if resp.StatusCode != 303 {
		t.Fatalf("unpin = %d", resp.StatusCode)
	}
	_, body = f.browserGet(t, "/", cookie)
	if strings.Contains(body, `repo-pinned`) {
		t.Fatalf("unpinned repository is still marked pinned:\n%s", body)
	}
}
func TestHomeContributorsAreForgeWideAndRespectVisibility(t *testing.T) {
	t.Parallel()
	f := browserFixture(t)
	f.addWriter(t) // wilbur
	f.publish(f.repo)

	public, err := f.srv.Repos.Create("public-extra", repo.CreateOptions{Owner: f.ownerID, Visibility: repo.Public})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(public); err != nil {
		t.Fatal(err)
	}
	f.publish(public.Name)

	hidden, err := f.srv.Repos.Create("private-extra", repo.CreateOptions{Owner: f.ownerID, Visibility: repo.Private})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.srv.Index.Upsert(hidden); err != nil {
		t.Fatal(err)
	}

	head := strings.Repeat("a", 40)
	pushChange := func(repo, id string) {
		t.Helper()
		work := f.issuesRepo(t, map[string]string{
			"changes/" + id + "/change.md": requestFileMerged(
				"Merged in "+repo, "main", head, "wilbur", "keenan", nil),
			"changes/" + id + "/approvals/keenan.md": approvalFile("main", head),
		})
		if _, errs, err := f.git(work, "push", f.sshURL(repo), "HEAD:refs/heads/vole"); err != nil {
			t.Fatalf("push metadata to %s: %v\n%s", repo, err, errs)
		}
	}
	pushChange(f.repo, "01M5JR2JK29KKMAA1T9MDNTR21")
	pushChange(public.Name, "01M5JR2JK29KKMAA1T9MDNTR22")
	pushChange(hidden.Name, "01M5JR2JK29KKMAA1T9MDNTR23")

	_, body := f.get("/")
	for _, want := range []string{
		`class="home-contributors"`,
		`<h2>Contributors</h2>`,
		`href="/-/u">all users</a>`,
		`href="/-/u/wilbur"`, `data-tip="2 changes merged"`,
		`href="/-/u/keenan"`, `data-tip="2 reviews"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("home contributors missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `data-tip="3 changes merged"`) {
		t.Fatalf("home contributors leaked private repository activity:\n%s", body)
	}

	_, cookie := f.browserSession(t, f.ownerID)
	_, body = f.browserGet(t, "/", cookie)
	for _, want := range []string{`data-tip="3 changes merged"`, `data-tip="3 reviews"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("signed-in home contributors missing %q:\n%s", want, body)
		}
	}
}
