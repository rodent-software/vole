package ci

import (
	"strings"
	"testing"
)

const refImageA = `version: v1alpha3
name: agent
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo image-a
`

const refImageB = `version: v1alpha3
name: agent
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo image-b
`

const commitA = "0123456789abcdef0123456789abcdef01234567"
const commitB = "89abcdef0123456789abcdef0123456789abcdef"

func refWorkflow(ref string) string {
	return "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      path: .vole/images/agent.yaml\n      ref: " + ref + "\n    guest: linux-amd64\n    steps:\n      - run: true\n"
}

func TestCrossRepoImageParsesAndResolves(t *testing.T) {
	t.Parallel()
	wf, problems := Parse(".vole/workflows/ci.yaml", refWorkflow(commitA))
	if len(problems) > 0 {
		t.Fatalf("parse problems: %v", problems)
	}
	job := wf.Jobs[0]
	if job.ImageRepo != "factory" || job.ImagePath != ".vole/images/agent.yaml" || job.ImageRef != commitA {
		t.Fatalf("source = %+v", job)
	}
	if job.ImageFile != "agent" || job.Image != "file:agent" {
		t.Fatalf("image = %q file = %q", job.Image, job.ImageFile)
	}

	resolver := ImageResolverFunc(func(repo, imagePath, ref string) (string, error) {
		if repo != "factory" || imagePath != ".vole/images/agent.yaml" {
			t.Fatalf("resolved %s:%s", repo, imagePath)
		}
		if ref == commitA {
			return refImageA, nil
		}
		return refImageB, nil
	})
	wfs, problems := CheckWithResolver(map[string]string{".vole/workflows/ci.yaml": refWorkflow(commitA)}, resolver)
	if len(problems) > 0 {
		t.Fatalf("resolution problems: %v", problems)
	}
	got := wfs[0].Jobs[0]
	if got.ImageDefinition != refImageA || got.ImageSHA != ImageDigest(refImageA) {
		t.Fatalf("not pinned: %+v", got)
	}
	if got.ImageRepo != "factory" || got.ImagePath != ".vole/images/agent.yaml" || got.ImageRef != commitA {
		t.Fatalf("provenance lost: %+v", got)
	}

	wfsB, problems := CheckWithResolver(map[string]string{".vole/workflows/ci.yaml": refWorkflow(commitB)}, resolver)
	if len(problems) > 0 {
		t.Fatalf("second resolution problems: %v", problems)
	}
	other := wfsB[0].Jobs[0]
	if other.ImageDefinition == got.ImageDefinition || other.ImageSHA == got.ImageSHA {
		t.Fatal("different commit bytes did not produce a different pinned definition/digest")
	}
}

func TestCrossRepoImageRejectsBadSyntax(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"unsupported ref namespace", refWorkflow("refs/remotes/origin/main"), "not a supported ref"},
		{"bad branch ref", refWorkflow("refs/heads/../main"), "not a valid branch ref"},
		{"short sha", refWorkflow("0123456789abcdef"), "not an immutable full-length commit SHA"},
		{"uppercase sha", refWorkflow(strings.ToUpper(commitA)), "not an immutable full-length commit SHA"},
		{"unknown key", "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      path: .vole/images/agent.yaml\n      ref: " + commitA + "\n      branch: main\n    guest: linux-amd64\n    steps:\n      - run: true\n", "not a known key"},
		{"duplicate repo", "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      repo: other\n      path: .vole/images/agent.yaml\n      ref: " + commitA + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "specified more than once"},
		{"duplicate path", "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      path: .vole/images/agent.yaml\n      path: .vole/images/other.yaml\n      ref: " + commitA + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "specified more than once"},
		{"duplicate ref", "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      path: .vole/images/agent.yaml\n      ref: " + commitA + "\n      ref: " + commitB + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "specified more than once"},
		{"missing repo", "version: 1\njobs:\n  test:\n    image-file:\n      path: .vole/images/agent.yaml\n      ref: " + commitA + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "repository name is required"},
		{"missing path", "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      ref: " + commitA + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "image path is required"},
		{"missing ref", "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      path: .vole/images/agent.yaml\n    guest: linux-amd64\n    steps:\n      - run: true\n", "commit ref is required"},
		{"repo path", "version: 1\njobs:\n  test:\n    image-file:\n      repo: ../../etc\n      path: .vole/images/agent.yaml\n      ref: " + commitA + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "not a repository name"},
		{"repo url", "version: 1\njobs:\n  test:\n    image-file:\n      repo: https://forge.test/factory\n      path: .vole/images/agent.yaml\n      ref: " + commitA + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "not a repository name"},
		{"traversal path", "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      path: .vole/images/../agent.yaml\n      ref: " + commitA + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "relative path directly under"},
		{"subdirectory path", "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      path: .vole/images/sub/agent.yaml\n      ref: " + commitA + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "not a subdirectory"},
		{"non-image path", "version: 1\njobs:\n  test:\n    image-file:\n      repo: factory\n      path: README.md\n      ref: " + commitA + "\n    guest: linux-amd64\n    steps:\n      - run: true\n", "directly under .vole/images"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse(".vole/workflows/ci.yaml", tc.src)
			if len(problems) == 0 {
				t.Fatalf("accepted invalid mapping:\n%s", tc.src)
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}
}

func TestCrossRepoImageResolutionRejectsSourceErrors(t *testing.T) {
	t.Parallel()
	files := map[string]string{".vole/workflows/ci.yaml": refWorkflow(commitA)}
	for _, tc := range []struct {
		name string
		res  ImageResolverFunc
		want string
	}{
		{"missing repo", func(string, string, string) (string, error) {
			return "", errString("repository \"factory\" does not exist")
		}, "does not exist"},
		{"missing commit", func(string, string, string) (string, error) { return "", errString("commit missing") }, "commit missing"},
		{"missing file", func(string, string, string) (string, error) {
			return "", errString(".vole/images/agent.yaml does not exist")
		}, "does not exist"},
		{"invalid definition", func(string, string, string) (string, error) {
			return "version: v1alpha3\nname: wrong\nbootstrap: ubuntu-24.04.5-amd64\n", nil
		}, "must match the definition name"},
		{"guest mismatch", func(string, string, string) (string, error) {
			return strings.Replace(refImageA, "ubuntu-24.04.5-amd64", "ubuntu-24.04.5-arm64", 1), nil
		}, "does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := CheckWithResolver(files, tc.res)
			if len(problems) == 0 {
				t.Fatal("resolution error was accepted")
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestPreReceiveAcceptsValidRemoteSyntaxWithoutResolver(t *testing.T) {
	t.Parallel()
	_, problems := checkWithImages(
		map[string]string{".vole/workflows/ci.yaml": refWorkflow(commitA)},
		nil, nil, true)
	if len(problems) > 0 {
		t.Fatalf("valid remote syntax rejected at push: %v", problems)
	}
	// Branch and tag refs are accepted at push and resolved when queued.
	for _, ref := range []string{"refs/heads/main", "refs/tags/v1.2.3", "main", "v1.2.3"} {
		_, problems = checkWithImages(
			map[string]string{".vole/workflows/ci.yaml": refWorkflow(ref)},
			nil, nil, true)
		if len(problems) > 0 {
			t.Fatalf("valid ref %q rejected at push: %v", ref, problems)
		}
	}
	// Malformed syntax is still refused locally.
	_, problems = checkWithImages(
		map[string]string{".vole/workflows/ci.yaml": refWorkflow("0123456789abcdef")},
		nil, nil, true)
	if len(problems) == 0 {
		t.Fatal("short SHA accepted at push")
	}
}

func TestLocalImageBehaviorUnchanged(t *testing.T) {
	t.Parallel()
	files := map[string]string{".vole/workflows/ci.yaml": "version: 1\njobs:\n  test:\n    image-file: go\n    guest: linux-amd64\n    steps:\n      - run: true\n"}
	images := map[string]string{".vole/images/go.yaml": validScratchImage}
	wfs, problems := CheckWithImages(files, images)
	if len(problems) > 0 {
		t.Fatalf("local image problems: %v", problems)
	}
	job := wfs[0].Jobs[0]
	if job.ImageFile != "go" || job.Image != "file:go" || job.ImageDefinition != validScratchImage || job.ImageSHA != ImageDigest(validScratchImage) {
		t.Fatalf("local image changed: %+v", job)
	}
	if job.ImageRepo != "" || job.ImagePath != "" || job.ImageRef != "" {
		t.Fatalf("local image gained provenance: %+v", job)
	}
}

func TestCrossRepoImageFailurePropagatesToDependentJobs(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		".vole/workflows/ci.yaml": `version: 1
jobs:
  local:
    image-file: go
    guest: linux-amd64
    steps:
      - run: true
  remote:
    image-file:
      repo: factory
      path: .vole/images/agent.yaml
      ref: ` + commitA + `
    guest: linux-amd64
    steps:
      - run: true
  dependent:
    needs: [remote]
    image-file: go
    guest: linux-amd64
    steps:
      - run: true
  chained:
    needs: [dependent]
    image-file: go
    guest: linux-amd64
    steps:
      - run: true
`,
	}
	images := map[string]string{".vole/images/go.yaml": validScratchImage}
	resolver := ImageResolverFunc(func(string, string, string) (string, error) {
		return "", errString("repository \"factory\" does not exist or is not accessible")
	})
	wfs, problems := checkWithImagesOptions(files, images, resolver, checkOptions{perJobImageErrors: true})
	if len(problems) > 0 {
		t.Fatalf("resolution problem leaked out of its job: %v", problems)
	}
	jobs := map[string]Job{}
	for _, job := range wfs[0].Jobs {
		jobs[job.ID] = job
	}
	if jobs["local"].ImageError != "" || jobs["local"].ImageSHA == "" {
		t.Fatalf("local job = %+v, want runnable with a pinned local image", jobs["local"])
	}
	if jobs["remote"].ImageError == "" {
		t.Fatal("remote image failure did not mark its job")
	}
	if !strings.Contains(jobs["dependent"].ImageError, "dependency remote was skipped") {
		t.Fatalf("dependent ImageError = %q", jobs["dependent"].ImageError)
	}
	if !strings.Contains(jobs["chained"].ImageError, "dependency dependent was skipped") {
		t.Fatalf("transitive dependent ImageError = %q", jobs["chained"].ImageError)
	}
}

func TestCrossRepoImageResolvesMutableRefAndPinsCommit(t *testing.T) {
	t.Parallel()
	const requested = "refs/heads/main"
	resolver := PinnedImageResolverFunc(func(repo, imagePath, ref string) (ImageResolution, error) {
		if repo != "factory" || imagePath != ".vole/images/agent.yaml" || ref != requested {
			t.Fatalf("resolved %s:%s@%s", repo, imagePath, ref)
		}
		return ImageResolution{Content: refImageA, Commit: commitA}, nil
	})
	wfs, problems := CheckWithResolver(map[string]string{".vole/workflows/ci.yaml": refWorkflow(requested)}, resolver)
	if len(problems) > 0 {
		t.Fatalf("resolution problems: %v", problems)
	}
	job := wfs[0].Jobs[0]
	if job.ImageDefinition != refImageA || job.ImageSHA != ImageDigest(refImageA) ||
		job.ImageRef != commitA || job.ImageRequestedRef != requested ||
		job.ImageRepo != "factory" || job.ImagePath != ".vole/images/agent.yaml" {
		t.Fatalf("mutable image pin = %+v, want resolved %s from %s", job, commitA, requested)
	}
	if got := PinProvenance(job.ImageRepo+":"+job.ImagePath, job.ImageRequestedRef, job.ImageRef); got !=
		"factory:.vole/images/agent.yaml@refs/heads/main (resolved "+commitA+")" {
		t.Fatalf("provenance = %q", got)
	}
}

func TestCrossRepoImageRejectsPinnedResolverInvalidCommit(t *testing.T) {
	t.Parallel()
	for _, commit := range []string{"", "refs/heads/main", strings.ToUpper(commitA), "abcdef01"} {
		resolver := PinnedImageResolverFunc(func(repo, imagePath, ref string) (ImageResolution, error) {
			return ImageResolution{Content: refImageA, Commit: commit}, nil
		})
		_, problems := CheckWithResolver(map[string]string{".vole/workflows/ci.yaml": refWorkflow("refs/heads/main")}, resolver)
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), "invalid resolved commit") {
			t.Fatalf("invalid resolved commit %q: problems = %v", commit, problems)
		}
	}
}
