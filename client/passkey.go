package client

import (
	"fmt"
	"strings"
	"time"
)

// PasskeyEnrollment is a one-time link for adding a passkey on another device.
// The server returns the secret once; the caller prints it without writing it
// anywhere else.
type PasskeyEnrollment struct {
	Link    string
	Expires time.Time
}

// EnrollPasskey asks the instance for a short-lived passkey enrollment link over
// the account's SSH key. The link names the same account the key resolves to;
// no admin right is needed.
func EnrollPasskey(gitDir, remote string) (*PasskeyEnrollment, error) {
	host, port, _, err := SSHTarget(gitDir, remote)
	if err != nil {
		return nil, err
	}
	out, err := RunSSH(host, port, "vole-passkey-enroll")
	if err != nil {
		return nil, fmt.Errorf("cannot create a passkey enrollment link from %s: %w", host, err)
	}
	return parsePasskeyEnrollment(out)
}

func parsePasskeyEnrollment(out string) (*PasskeyEnrollment, error) {
	var e PasskeyEnrollment
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(key) {
		case "enrollment":
			e.Link = value
		case "expires":
			t, perr := time.Parse(time.RFC3339, value)
			if perr != nil {
				return nil, fmt.Errorf("passkey enroll: cannot parse expiry %q: %w", value, perr)
			}
			e.Expires = t
		}
	}
	if e.Link == "" || e.Expires.IsZero() {
		return nil, fmt.Errorf("passkey enroll: cannot parse response %q", strings.TrimSpace(out))
	}
	return &e, nil
}
