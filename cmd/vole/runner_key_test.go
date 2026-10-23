package main

// A runner has to know, before it starts a build, which key it will sign with and
// whether the server will accept it. These tests pin the part that runs locally: the
// key is found where an operator would expect to have put it, and a key it cannot
// use is an error at startup rather than a refusal after the build.

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestSigningKeyComesFromTheSSHCommand(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci")
	writePrivateKey(t, path)

	for _, command := range []string{
		"ssh -i " + path,
		"ssh -o BatchMode=yes -i " + path,
		"ssh -i" + path,
	} {
		t.Setenv("VOLE_SSH_COMMAND", command)
		t.Setenv("GIT_SSH_COMMAND", "")
		if got := keyFromSSHCommand(); got != path {
			t.Fatalf("%q gave %q, want %q", command, got, path)
		}
	}

	// GIT_SSH_COMMAND is what the git operations inside the checkout use, so a runner
	// configured that way signs with the same key without being told twice.
	t.Setenv("VOLE_SSH_COMMAND", "")
	t.Setenv("GIT_SSH_COMMAND", "ssh -i "+path)
	if got := keyFromSSHCommand(); got != path {
		t.Fatalf("GIT_SSH_COMMAND gave %q", got)
	}
}

func TestSigningKeyLoadsAndReportsItsFingerprint(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci")
	pub := writePrivateKey(t, path)
	want := ssh.FingerprintSHA256(pub)

	key, fingerprint, pubPath, err := loadSigningKey(path)
	if err != nil {
		t.Fatal(err)
	}
	if fingerprint != want {
		t.Fatalf("fingerprint = %q, want %q", fingerprint, want)
	}
	if len(key) != ed25519.PrivateKeySize {
		t.Fatalf("key has %d bytes", len(key))
	}
	// git signs a commit with the *public* key, so a key that arrived without one has
	// a .pub written for it rather than making the operator find it.
	line, err := os.ReadFile(pubPath)
	if err != nil {
		t.Fatalf("no public key at %s: %v", pubPath, err)
	}
	pub2, _, _, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil {
		t.Fatalf("the public key file does not parse: %v", err)
	}
	if ssh.FingerprintSHA256(pub2) != want {
		t.Fatalf("public key file is for %s, want %s", ssh.FingerprintSHA256(pub2), want)
	}

	// No key anywhere: say what to pass, rather than failing inside the signing step.
	t.Setenv("VOLE_SSH_COMMAND", "")
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("HOME", filepath.Join(dir, "empty-home"))
	if _, _, _, err := loadSigningKey(""); err == nil || !strings.Contains(err.Error(), "--key") {
		t.Fatalf("missing key gave %v", err)
	}

	// A key that cannot sign is refused before any work is leased.
	other := filepath.Join(dir, "text")
	if err := os.WriteFile(other, []byte("not a key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := loadSigningKey(other); err == nil {
		t.Fatal("a file that is not a key was accepted")
	}
}

// TestARunnerRefusesAKeyTheServerWillNotAccept: the check happens on connect. The
// alternative is discovering it when the finish is refused, after the build.
func TestARunnerRefusesAKeyTheServerWillNotAccept(t *testing.T) {
	who := runnerReply{Name: "ci-runner-1", Account: "01ABC", Keys: []string{"SHA256:mine"}}
	if err := checkSigningKey(who, "SHA256:mine"); err != nil {
		t.Fatalf("the account's own key was refused: %v", err)
	}
	err := checkSigningKey(who, "SHA256:somebody-elses")
	if err == nil {
		t.Fatal("a key from another account was accepted")
	}
	if !strings.Contains(err.Error(), "SHA256:somebody-elses") || !strings.Contains(err.Error(), "--key") {
		t.Fatalf("the refusal does not say what to do: %v", err)
	}
}

// writePrivateKey writes an unencrypted ed25519 key the way a CI image would have it
// and returns the public key.
func writePrivateKey(t *testing.T, path string) ssh.PublicKey {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	blk, err := ssh.MarshalPrivateKey(priv, "ci-runner")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(blk), 0o600); err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return sshPub
}
