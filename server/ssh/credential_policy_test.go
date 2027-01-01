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
		{"vole-run-log", "demo.git", "01M6FFY0BARR9YDQ3KK64VQ0MG", "0", "0"},
		{"vole-run-artifacts", "demo.git", "01M6FFY0BARR9YDQ3KK64VQ0MG"},
		{"vole-run-artifact", "demo.git", "01M6FFY0BARR9YDQ3KK64VQ0MG", "ui-screenshots"},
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
		{"vole-run-log", "demo.git", "01M6FFY0BARR9YDQ3KK64VQ0MG", "0"},
		{"vole-run-log", "demo.git", "01M6FFY0BARR9YDQ3KK64VQ0MG", "0", "0", "extra"},
		{"vole-run-artifacts", "demo.git"},
		{"vole-run-artifacts", "demo.git", "01M6FFY0BARR9YDQ3KK64VQ0MG", "extra"},
		{"vole-run-artifact", "demo.git", "01M6FFY0BARR9YDQ3KK64VQ0MG"},
		{"vole-run-artifact", "demo.git", "01M6FFY0BARR9YDQ3KK64VQ0MG", "ui-screenshots", "extra"},
		{"vole-run-show", "demo.git", "01M6FFY0BARR9YDQ3KK64VQ0MG"},
		{"vole-runner"},
		{"vole-library-consumers", "demo.git"},
		{"vole-library-pin-update", "demo.git"},
		{"sh", "-c", "true"},
	} {
		if runCredentialAllows(argv) {
			t.Errorf("runCredentialAllows(%v) = true, want false", argv)
		}
	}
}
