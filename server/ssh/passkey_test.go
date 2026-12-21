package ssh

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/identity"
)

func TestPasskeyEnrollVerbCreatesShortLivedLink(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, func(cfg *Config) {
		cfg.PublicURL = "https://forge.example.com/"
	})

	out, errs, code := runOverSSH(t, h, h.keyPath, "vole-passkey-enroll", "")
	if code != 0 {
		t.Fatalf("passkey enroll: code=%d stdout=%q stderr=%q", code, out, errs)
	}
	if errs != "" {
		t.Fatalf("passkey enroll wrote stderr: %q", errs)
	}
	link, expires := parseEnrollmentOutput(t, out)
	if !strings.HasPrefix(link, "https://forge.example.com/-/invite#") {
		t.Fatalf("link = %q, want the configured origin and fragment token", link)
	}
	if d := time.Until(expires); d <= 0 || d > identity.DeviceEnrollTTL+2*time.Second {
		t.Fatalf("expiry %s is not within the device enrollment TTL (%s)", expires, identity.DeviceEnrollTTL)
	}
	token := strings.TrimPrefix(link, "https://forge.example.com/-/invite#")
	acct, err := h.ident.InviteAccount(token)
	if err != nil {
		t.Fatalf("the link token does not resolve: %v", err)
	}
	if acct.Name != "writer" {
		t.Fatalf("link belongs to %q, want writer", acct.Name)
	}

	// A second request supersedes the first link rather than leaving two live
	// credentials for the same account.
	secondOut, secondErrs, secondCode := runOverSSH(t, h, h.keyPath, "vole-passkey-enroll", "")
	if secondCode != 0 {
		t.Fatalf("second passkey enroll: code=%d stdout=%q stderr=%q", secondCode, secondOut, secondErrs)
	}
	secondLink, _ := parseEnrollmentOutput(t, secondOut)
	secondToken := strings.TrimPrefix(secondLink, "https://forge.example.com/-/invite#")
	if _, err := h.ident.InviteAccount(token); err == nil {
		t.Fatal("the first link still resolves after a second was issued")
	}
	if _, err := h.ident.InviteAccount(secondToken); err != nil {
		t.Fatalf("the second link does not resolve: %v", err)
	}
}

func TestPasskeyEnrollRefusesBots(t *testing.T) {
	t.Parallel()
	h := newHarnessWith(t, func(cfg *Config) {
		cfg.PublicURL = "https://forge.example.com"
	})
	botKey, botPub := keypair(t, filepath.Join(h.dir, "bot"))
	if _, err := h.ident.CreateBot("bot", access.None, botPub, "test"); err != nil {
		t.Fatal(err)
	}
	out, errs, code := runOverSSH(t, h, botKey, "vole-passkey-enroll", "")
	if code == 0 {
		t.Fatalf("a bot account created an enrollment link: stdout=%q stderr=%q", out, errs)
	}
	if !strings.Contains(out+errs, "bot") {
		t.Fatalf("refusal does not explain the bot account: stdout=%q stderr=%q", out, errs)
	}
}

func parseEnrollmentOutput(t *testing.T, out string) (string, time.Time) {
	t.Helper()
	var link string
	var expires time.Time
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "enrollment":
			link = value
		case "expires":
			parsed, err := time.Parse(time.RFC3339, value)
			if err != nil {
				t.Fatalf("expiry %q: %v", value, err)
			}
			expires = parsed
		}
	}
	if link == "" || expires.IsZero() {
		t.Fatalf("cannot parse enrollment output:\n%s", out)
	}
	return link, expires
}
