package ssh

// A front-door instance has no SSH listener, so it has no host key of its own.
// What a job still needs is the key it will see when it connects: sshd's. These
// tests cover reading it, refusing to start without it, and refusing to accept
// connections when there is nothing to present.

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	xssh "golang.org/x/crypto/ssh"
)

// canonicalKey is an authorized_keys line without its comment, which is the form
// both host-key paths produce.
func canonicalKey(t *testing.T, line string) string {
	t.Helper()
	k, _, _, _, err := xssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}
	return strings.TrimSpace(string(xssh.MarshalAuthorizedKey(k)))
}

func TestFrontDoorCarriesSshdsHostKeyInALease(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	_, pubLine := keypair(t, filepath.Join(dir, "sshd"))
	pubPath := filepath.Join(dir, "sshd.pub")
	privatePath := filepath.Join(dir, "data_host_key")

	srv, err := New(Config{
		Log:               discardLogger(),
		PublicHostKeyPath: pubPath,
		HostKeyPath:       privatePath,
	})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(func() { srv.Close() })

	// The comment is not part of the key, and the built-in path's line has none
	// either; what has to match is the key itself.
	if got, want := srv.hostKey, canonicalKey(t, pubLine); got != want {
		t.Errorf("lease host key is %q, want sshd's %q", got, want)
	}
	// Creating a private key nobody presents would be a secret with no purpose.
	if _, err := os.Stat(privatePath); !os.IsNotExist(err) {
		t.Errorf("a private host key was created at %s", privatePath)
	}

	// There is no signer, so there is no SSH listener this server can accept on.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if err := srv.Serve(ln); err == nil {
		t.Fatal("a front-door server accepted SSH connections")
	}
}

func TestFrontDoorRefusesToStartWithoutTheHostKey(t *testing.T) {
	t.Parallel()
	_, err := New(Config{
		Log:               discardLogger(),
		PublicHostKeyPath: filepath.Join(t.TempDir(), "missing.pub"),
	})
	if err == nil {
		t.Fatal("a front-door server started with no sshd host key")
	}
	if !strings.Contains(err.Error(), "missing.pub") {
		t.Errorf("the error does not name the file: %v", err)
	}
}

func TestFrontDoorRefusesAFileThatIsNotAKey(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "sshd.pub")
	if err := os.WriteFile(path, []byte("not a key\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Log: discardLogger(), PublicHostKeyPath: path}); err == nil {
		t.Fatal("a file that is not a key was accepted as the host key")
	}
}
