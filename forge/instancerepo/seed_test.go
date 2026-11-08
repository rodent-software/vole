package instancerepo

import (
	"strings"
	"testing"
)

// The landing page renders the heading from instance_name, so the starter
// introduction must not repeat it, and it must point at the repository that
// holds the file it asks the reader to edit.
func TestTemplateIntroductionHasNoHeaderAndLinksItsRepository(t *testing.T) {
	t.Parallel()
	readme := string(Template("acme-instance")["profile/README.md"])
	if strings.HasPrefix(strings.TrimSpace(readme), "#") {
		t.Fatalf("profile/README.md starts with a header: %q", readme)
	}
	if !strings.Contains(readme, "`profile/README.md`") ||
		!strings.Contains(readme, "](/r/acme-instance)") {
		t.Fatalf("profile/README.md does not explain how to customize the introduction: %q", readme)
	}
}

func TestTemplateIntroductionWithoutARepositoryNameStaysText(t *testing.T) {
	t.Parallel()
	readme := string(Template("")["profile/README.md"])
	if strings.Contains(readme, "](") {
		t.Fatalf("profile/README.md with no repository name has a link: %q", readme)
	}
}
