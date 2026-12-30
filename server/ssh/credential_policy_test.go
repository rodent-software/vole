package ssh

import "testing"

func TestRunCredentialAllowedVerbs(t *testing.T) {
	t.Parallel()
	for _, argv := range [][]string{
		{"vole-whoami"},
		{"vole-whoami", "demo.git"},
		{"git-upload-pack", "demo.git"},
		{"git-receive-pack", "demo.git"},
		{"git-lfs-transfer", "demo.git", "upload"},
		{"vole-library-consumers", "demo.git"},
		{"vole-library-pin-update", "demo.git", "consumer.git", ".vole/workflows/agent.yaml", "0123456789abcdef0123456789abcdef01234567", "Update pin", "-"},
	} {
		if !runCredentialAllows(argv) {
			t.Errorf("runCredentialAllows(%v) = false, want true", argv)
		}
	}
	for _, argv := range [][]string{
		nil,
		{},
		{"vole-whoami", "demo.git", "extra"},
		{"git-upload-pack"},
		{"git-upload-pack", "demo.git", "extra"},
		{"git-lfs-transfer", "demo.git"},
		{"git-lfs-transfer", "demo.git", "upload", "extra"},
		{"vole-admin", "list"},
		{"vole-runner"},
		{"vole-library-pin-update", "demo.git"},
		{"sh", "-c", "true"},
	} {
		if runCredentialAllows(argv) {
			t.Errorf("runCredentialAllows(%v) = true, want false", argv)
		}
	}
}
