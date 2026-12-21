package ssh

// A passkey enrollment link for another device, authorized by the account's
// ordinary SSH key.
//
//	vole-passkey-enroll
//
// The command has no arguments: the key already names the account. It answers
// with a one-time link in the fragment form the invite page consumes, and the
// link expires quickly because the person requested it while holding the new
// device. Bots and per-run credentials are refused elsewhere or by the identity
// store, so an automation key cannot mint a browser credential.

import (
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"rodent.software/vole/forge/identity"
)

func (s *Server) servePasskeyEnroll(ch io.Writer, user string) int {
	if s.cfg.Identity == nil {
		fmt.Fprint(ch, "vole: this instance has no identity store\n")
		return 1
	}
	base := strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/")
	if base == "" {
		fmt.Fprint(ch, "vole: browser sign-in is not configured: public_url is not set\n")
		return 1
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		fmt.Fprint(ch, "vole: browser sign-in needs public_url to be an https URL\n")
		return 1
	}
	inv, err := s.cfg.Identity.Invite(user, user, identity.DeviceEnrollTTL)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	fmt.Fprintf(ch, "enrollment: %s/-/invite#%s\n", base, inv.Token)
	fmt.Fprintf(ch, "expires: %s\n", inv.Expires.UTC().Format(time.RFC3339))
	return 0
}
