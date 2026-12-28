package ci

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const callCommitA = "0123456789abcdef0123456789abcdef01234567"
const callCommitB = "89abcdef0123456789abcdef0123456789abcdef"

const calledLibraryImage = `version: v1alpha3
name: agent
platform: linux/amd64
bootstrap: ubuntu-24.04.5-amd64
build:
  shell: /bin/sh -c
  steps:
    - run: echo library-image
`

func calledWorkflow(script string) string {
	return `version: 1
name: Reviewer
on:
  workflow-call:
    inputs:
      model:
        type: string
        default: default-model
      dry-run:
        type: boolean
        default: "false"
    secrets:
      DEEPSEEK_API_KEY:
        required: true
      OPTIONAL_TOKEN:
        required: false
jobs:
  review:
    name: Review the change
    guest: linux-amd64
    image-file: agent
    runs-on: linux-kvm
    network: bridge
    timeout: 45m
    acts-as: rodent-reviewer
    secrets: [DEEPSEEK_API_KEY]
    steps:
      - run: bash "$VOLE_LIBRARY_ROOT/.vole/agents/review.sh"
`
}

func callerWorkflow(ref string, extra string) string {
	return `version: 1
on:
  change-request:
    types: [opened, updated]
jobs:
  review:
    uses: factory/.vole/workflows/reviewer.yaml@` + ref + `
    with:
      model: deepseek/deepseek-flash
    secrets:
      DEEPSEEK_API_KEY: MODEL_API_KEY
` + extra
}

type callResolver struct {
	files map[string][]LibraryFile
	image ImageResolver
}

func (r callResolver) ResolveLibrary(repo, ref string) ([]LibraryFile, error) {
	if repo != "factory" {
		return nil, errString("repository \"" + repo + "\" does not exist or is not accessible")
	}
	files, ok := r.files[ref]
	if !ok {
		return nil, errString("commit " + ref + " does not exist in repository \"factory\"")
	}
	return files, nil
}

func (r callResolver) ResolveImage(repo, path, ref string) (string, error) {
	if r.image != nil {
		return r.image.ResolveImage(repo, path, ref)
	}
	return "", errString("no image resolution configured")
}

func libraryFiles(script string) []LibraryFile {
	return []LibraryFile{
		{Path: ".vole/workflows/reviewer.yaml", Content: []byte(calledWorkflow(script)), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
		{Path: ".vole/agents/review.sh", Content: []byte(script), Mode: LibraryFileExec},
	}
}

func TestReusableWorkflowResolvesInputsSecretsImageAndLibrary(t *testing.T) {
	t.Parallel()
	scriptA := "#!/bin/sh\necho A\n"
	scriptB := "#!/bin/sh\necho B\n"
	filesA := libraryFiles(scriptA)
	filesB := libraryFiles(scriptB)
	res := callResolver{files: map[string][]LibraryFile{callCommitA: filesA, callCommitB: filesB}}

	wfs, problems := CheckWithResolver(map[string]string{
		".vole/workflows/review.yaml": callerWorkflow(callCommitA, ""),
	}, res)
	if len(problems) > 0 {
		t.Fatalf("resolution problems: %v", problems)
	}
	if len(wfs) != 1 || len(wfs[0].Jobs) != 1 {
		t.Fatalf("workflows/jobs = %+v", wfs)
	}
	job := wfs[0].Jobs[0]
	if job.ID != "review" || job.Name != "Review the change" || job.Platform != "linux" ||
		job.Architecture != "amd64" || job.Network != "bridge" || job.Timeout.String() != "45m0s" ||
		job.Bot != "rodent-reviewer" {
		t.Fatalf("resolved job fields = %+v", job)
	}
	if len(job.Labels) != 1 || job.Labels[0] != "linux-kvm" || len(job.Steps) != 1 ||
		!strings.Contains(job.Steps[0].Run, "$VOLE_LIBRARY_ROOT") {
		t.Fatalf("resolved labels/steps = %+v / %+v", job.Labels, job.Steps)
	}
	if job.ImageFile != "agent" || job.Image != "file:agent" ||
		job.ImageDefinition != calledLibraryImage || job.ImageSHA != ImageDigest(calledLibraryImage) ||
		job.ImageRepo != "factory" || job.ImagePath != ".vole/images/agent.yaml" || job.ImageRef != callCommitA {
		t.Fatalf("library image was not pinned relative to the library commit: %+v", job)
	}
	if job.InputValues["model"] != "deepseek/deepseek-flash" || job.InputValues["dry-run"] != "false" {
		t.Fatalf("resolved inputs = %v", job.InputValues)
	}
	if len(job.Secrets) != 1 || job.Secrets[0] != "DEEPSEEK_API_KEY" ||
		job.SecretSources["DEEPSEEK_API_KEY"] != "MODEL_API_KEY" {
		t.Fatalf("resolved secrets = %v sources=%v", job.Secrets, job.SecretSources)
	}
	if job.Library == nil {
		t.Fatal("library pin missing")
	}
	wantCalled := calledWorkflow(scriptA)
	if job.Library.Repo != "factory" || job.Library.Path != ".vole/workflows/reviewer.yaml" ||
		job.Library.Ref != callCommitA ||
		job.Library.WorkflowSHA != GitBlobSHA([]byte(wantCalled)) ||
		job.Library.WorkflowDigest != ContentDigest([]byte(wantCalled)) ||
		job.Library.Digest != LibraryDigest(filesA) || len(job.Library.Files) != 3 {
		t.Fatalf("library pin = %+v", job.Library)
	}
	if job.Uses != nil || job.With != nil || job.SecretMapping != nil || job.CallError != "" {
		t.Fatalf("caller-only fields survived resolution: %+v", job)
	}

	// A different pinned commit resolves different bytes and a different digest.
	wfsB, problems := CheckWithResolver(map[string]string{
		".vole/workflows/review.yaml": callerWorkflow(callCommitB, ""),
	}, res)
	if len(problems) > 0 {
		t.Fatalf("commit B problems: %v", problems)
	}
	jobB := wfsB[0].Jobs[0]
	scriptAOf := func(files []LibraryFile) string {
		for _, f := range files {
			if f.Path == ".vole/agents/review.sh" {
				return string(f.Content)
			}
		}
		return ""
	}
	if jobB.Library.Digest == job.Library.Digest ||
		scriptAOf(jobB.Library.Files) != scriptB || scriptAOf(job.Library.Files) != scriptA ||
		jobB.Library.Ref != callCommitB {
		t.Fatalf("commit B did not pin its own bytes: %+v", jobB.Library)
	}
}

func TestReusableWorkflowSyntaxValidation(t *testing.T) {
	t.Parallel()
	validCalled := calledWorkflow("#!/bin/sh\n")
	validFiles := []LibraryFile{
		{Path: ".vole/workflows/reviewer.yaml", Content: []byte(validCalled), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
	}
	res := callResolver{files: map[string][]LibraryFile{callCommitA: validFiles}}

	parseCases := []struct {
		name string
		src  string
		want string
	}{
		{"branch ref", callerWorkflow("main", ""), "immutable full-length commit SHA"},
		{"tag ref", callerWorkflow("v1.2.3", ""), "immutable full-length commit SHA"},
		{"short sha", callerWorkflow("abcdef01", ""), "immutable full-length commit SHA"},
		{"uppercase sha", callerWorkflow(strings.ToUpper(callCommitA), ""), "immutable full-length commit SHA"},
		{"url", "version: 1\njobs:\n  review:\n    uses: https://example.test/factory/.vole/workflows/r.yaml@" + callCommitA + "\n", "not a reusable workflow reference"},
		{"traversal repo", "version: 1\njobs:\n  review:\n    uses: ../factory/.vole/workflows/r.yaml@" + callCommitA + "\n", "not a reusable workflow reference"},
		{"traversal path", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/../r.yaml@" + callCommitA + "\n", "not a reusable workflow reference"},
		{"subdirectory", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/sub/r.yaml@" + callCommitA + "\n", "directly under"},
		{"malformed repo", "version: 1\njobs:\n  review:\n    uses: Factory/.vole/workflows/r.yaml@" + callCommitA + "\n", "repository name"},
		{"non-ASCII workflow path", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/caf\u00e9.yaml@" + callCommitA + "\n", "ASCII-only"},
		{"non-portable workflow path", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/review$1.yaml@" + callCommitA + "\n", "character a workflow path cannot contain"},
		{"missing uses", "version: 1\njobs:\n  review:\n    uses:\n", "reusable workflow reference is required"},
		{"caller steps", callerWorkflow(callCommitA, "    steps:\n      - run: true\n"), "may not declare steps"},
		{"caller image", callerWorkflow(callCommitA, "    image-file: go\n    guest: linux-amd64\n"), "may not declare image-file"},
		{"caller runs-on", callerWorkflow(callCommitA, "    runs-on: linux\n"), "may not declare runs-on"},
		{"caller needs", callerWorkflow(callCommitA, "    needs: [review]\n"), "may not declare needs"},
		{"caller description", callerWorkflow(callCommitA, "    description: nope\n"), "may not declare description"},
		{"caller secrets list", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/r.yaml@" + callCommitA + "\n    secrets: [KEY]\n", "must map secrets"},
		{"caller unknown key", callerWorkflow(callCommitA, "    unknown-key: x\n"), "not a known key"},
		{"caller with expression", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/r.yaml@" + callCommitA + "\n    with:\n      model:\n        nested: x\n", "literal string"},
		{"caller secret bad name", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/r.yaml@" + callCommitA + "\n    secrets:\n      KEY: lower\n", "secret name"},
		{"caller reserved env secret", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/r.yaml@" + callCommitA + "\n    secrets:\n      VOLE_LIBRARY_ROOT: KEY\n", "set by the runner"},
		{"ordinary with", "version: 1\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    with:\n      model: x\n    steps:\n      - run: true\n", "only a job using uses"},
	}
	for _, tc := range parseCases {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := Parse(".vole/workflows/caller.yaml", tc.src)
			if len(problems) == 0 {
				t.Fatalf("accepted invalid caller:\n%s", tc.src)
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}

	// Callable workflow structure and trigger rules are validated when parsed.
	callableCases := []struct {
		name string
		src  string
		want string
	}{
		{"multi job", strings.Replace(validCalled, "jobs:\n  review:", "jobs:\n  review:", 1) + "", ""},
		{"other trigger", "version: 1\non:\n  workflow-call:\n  push:\n    branches: [main]\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n", "only declare on.workflow-call"},
		{"top concurrency", "version: 1\non:\n  workflow-call:\nconcurrency:\n  group: [workflow]\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n", "may not declare concurrency"},
		{"job concurrency", "version: 1\non:\n  workflow-call:\njobs:\n  review:\n    concurrency:\n      group: [job]\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n", "may not declare concurrency"},
		{"nested uses", "version: 1\non:\n  workflow-call:\njobs:\n  review:\n    uses: factory/.vole/workflows/other.yaml@" + callCommitA + "\n", "may not call another workflow"},
		{"undeclared job secret", "version: 1\non:\n  workflow-call:\n    secrets:\n      DECLARED:\n        required: false\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    secrets: [UNDECLARED]\n    steps:\n      - run: true\n", "not declared under on.workflow-call.secrets"},
		{"reserved env", "version: 1\non:\n  workflow-call:\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    env:\n      VOLE_LIBRARY_ROOT: /tmp/x\n    steps:\n      - run: true\n", "cannot be replaced"},
		{"bad call secret name", "version: 1\non:\n  workflow-call:\n    secrets:\n      lower:\n        required: true\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n", "secret name"},
		{"unknown call key", "version: 1\non:\n  workflow-call:\n    foo: bar\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n", "not a known key"},
	}
	callableCases[0].src = `version: 1
on:
  workflow-call:
jobs:
  one:
    image-file: agent
    guest: linux-amd64
    steps:
      - run: true
  two:
    image-file: agent
    guest: linux-amd64
    steps:
      - run: true
`
	callableCases[0].want = "exactly one job"
	for _, tc := range callableCases {
		t.Run("callable "+tc.name, func(t *testing.T) {
			_, problems := Parse(".vole/workflows/called.yaml", tc.src)
			if len(problems) == 0 {
				t.Fatalf("accepted invalid callable:\n%s", tc.src)
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}

	// Resolution validation: unknown/missing inputs, missing required secret,
	// undeclared secret mapping, wrong type.
	resolutionCases := []struct {
		name string
		src  string
		want string
	}{
		{"unknown input", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/reviewer.yaml@" + callCommitA + "\n    with:\n      nope: x\n    secrets:\n      DEEPSEEK_API_KEY: KEY\n", "not a declared input"},
		{"missing required input", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/reviewer.yaml@" + callCommitA + "\n", "required secret is missing"},
		{"missing required declared input", "", ""},
		{"bad input type", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/reviewer.yaml@" + callCommitA + "\n    with:\n      dry-run: maybe\n    secrets:\n      DEEPSEEK_API_KEY: KEY\n", "not true or false"},
		{"unknown secret", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/reviewer.yaml@" + callCommitA + "\n    secrets:\n      DEEPSEEK_API_KEY: KEY\n      EXTRA: SOURCE\n", "not declared under on.workflow-call.secrets"},
		{"missing required secret", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/reviewer.yaml@" + callCommitA + "\n", "required secret is missing"},
	}
	resolutionCases[2].src = "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/needs.yaml@" + callCommitA + "\n"
	resolutionCases[2].want = "needed is required"
	needsFiles := []LibraryFile{
		{Path: ".vole/workflows/needs.yaml", Content: []byte(`version: 1
on:
  workflow-call:
    inputs:
      needed:
        type: string
        required: true
jobs:
  review:
    image-file: agent
    guest: linux-amd64
    steps:
      - run: true
`), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
	}
	resNeeds := callResolver{files: map[string][]LibraryFile{callCommitA: needsFiles}}
	for _, tc := range resolutionCases {
		t.Run("resolve "+tc.name, func(t *testing.T) {
			r := res
			if tc.name == "missing required declared input" {
				r = resNeeds
			}
			_, problems := CheckWithResolver(map[string]string{
				".vole/workflows/caller.yaml": tc.src,
			}, r)
			if len(problems) == 0 {
				t.Fatalf("accepted invalid call resolution:\n%s", tc.src)
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}
}

func TestReusableWorkflowRejectsBadLibraryWorkflowAndMissingImage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		files []LibraryFile
		want  string
	}{
		{"missing workflow", []LibraryFile{{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode}}, "does not exist at commit"},
		{"not callable", []LibraryFile{{Path: ".vole/workflows/reviewer.yaml", Content: []byte("version: 1\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n"), Mode: LibraryFileMode}, {Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode}}, "not a callable workflow"},
		{"missing image", []LibraryFile{{Path: ".vole/workflows/reviewer.yaml", Content: []byte(calledWorkflow("x")), Mode: LibraryFileMode}}, "has no .vole/images/agent.yaml"},
		{"guest mismatch", []LibraryFile{{Path: ".vole/workflows/reviewer.yaml", Content: []byte(strings.Replace(calledWorkflow("x"), "guest: linux-amd64", "guest: linux-arm64", 1)), Mode: LibraryFileMode}, {Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode}}, "does not match"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := callResolver{files: map[string][]LibraryFile{callCommitA: tc.files}}
			_, problems := CheckWithResolver(map[string]string{
				".vole/workflows/caller.yaml": callerWorkflow(callCommitA, ""),
			}, res)
			if len(problems) == 0 {
				t.Fatal("bad library was accepted")
			}
			if joined := strings.Join(problems, "\n"); !strings.Contains(joined, tc.want) {
				t.Fatalf("problems = %v, want %q", problems, tc.want)
			}
		})
	}
}

func TestReusableWorkflowFailureSkipsOnlyAffectedJobAndDependents(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		".vole/workflows/ci.yaml": `version: 1
jobs:
  local:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo local
  reusable:
    uses: factory/.vole/workflows/reviewer.yaml@` + callCommitA + `
  dependent:
    needs: [reusable]
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo dependent
  chained:
    needs: [dependent]
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo chained
`,
	}
	verifyImage := strings.Replace(validScratchImage, "name: go", "name: verify", 1)
	images := map[string]string{".vole/images/verify.yaml": verifyImage}
	res := callResolver{files: map[string][]LibraryFile{}}
	wfs, problems := checkWithImagesOptions(files, images, res, checkOptions{perJobImageErrors: true})
	if len(problems) > 0 {
		t.Fatalf("per-job resolution problems leaked: %v", problems)
	}
	jobs := map[string]Job{}
	for _, job := range wfs[0].Jobs {
		jobs[job.ID] = job
	}
	if jobs["local"].SkipError() != "" || jobs["local"].ImageSHA == "" {
		t.Fatalf("local job = %+v", jobs["local"])
	}
	if jobs["reusable"].CallError == "" || jobs["reusable"].ImageError != "" {
		t.Fatalf("reusable job error = %+v", jobs["reusable"])
	}
	if !strings.Contains(jobs["dependent"].CallError, "dependency reusable was skipped") ||
		!strings.Contains(jobs["chained"].CallError, "dependency dependent was skipped") {
		t.Fatalf("dependent errors = %+v / %+v", jobs["dependent"], jobs["chained"])
	}
}

func TestReusableWorkflowPropagatesResolutionFailuresBeforeInvariants(t *testing.T) {
	t.Parallel()
	withPages := strings.Replace(calledWorkflow("#!/bin/sh\n"),
		"    steps:\n", "    pages:\n      path: dist\n    steps:\n", 1)
	library := []LibraryFile{
		{Path: ".vole/workflows/reviewer.yaml", Content: []byte(withPages), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
	}
	res := callResolver{
		files: map[string][]LibraryFile{callCommitA: library},
		image: ImageResolverFunc(func(string, string, string) (string, error) {
			return "", errString("image source is not accessible")
		}),
	}
	verifyImage := strings.Replace(validScratchImage, "name: go", "name: verify", 1)
	images := map[string]string{".vole/images/verify.yaml": verifyImage}
	workflows := map[string]string{
		".vole/workflows/ci.yaml": `version: 1
jobs:
  a:
    image-file:
      repo: factory
      path: .vole/images/missing.yaml
      ref: ` + callCommitA + `
    guest: linux-amd64
    steps:
      - run: true
  b:
    needs: [a]
    image-file: verify
    guest: linux-amd64
    pages:
      path: dist
    steps:
      - run: true
  c:
    uses: factory/.vole/workflows/reviewer.yaml@` + callCommitA + `
    secrets:
      DEEPSEEK_API_KEY: KEY
`,
	}
	wfs, problems := checkWithImagesOptions(workflows, images, res, checkOptions{perJobImageErrors: true})
	if len(problems) > 0 {
		t.Fatalf("per-job resolution problems leaked: %v", problems)
	}
	jobs := map[string]Job{}
	for _, job := range wfs[0].Jobs {
		jobs[job.ID] = job
	}
	if jobs["a"].ImageError == "" {
		t.Fatalf("failed-image job a = %+v", jobs["a"])
	}
	if !strings.Contains(jobs["b"].ImageError, "dependency a was skipped") {
		t.Fatalf("dependent job b = %+v, want dependency skip", jobs["b"])
	}
	if jobs["c"].CallError != "" || jobs["c"].Pages == nil {
		t.Fatalf("independent called job c was suppressed: %+v", jobs["c"])
	}
}

func TestValidateWorkflowInvariantsIgnoresRuntimeSkippedJobs(t *testing.T) {
	t.Parallel()
	withPages := strings.Replace(calledWorkflow("#!/bin/sh\n"),
		"    steps:\n", "    pages:\n      path: dist\n    steps:\n", 1)
	files := []LibraryFile{
		{Path: ".vole/workflows/reviewer.yaml", Content: []byte(withPages), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
	}
	res := callResolver{files: map[string][]LibraryFile{callCommitA: files}}
	caller := `version: 1
jobs:
  first:
    uses: factory/.vole/workflows/reviewer.yaml@` + callCommitA + `
    secrets:
      DEEPSEEK_API_KEY: KEY
  second:
    uses: factory/.vole/workflows/reviewer.yaml@` + callCommitA + `
    secrets:
      DEEPSEEK_API_KEY: KEY
`
	workflows := map[string]string{".vole/workflows/caller.yaml": caller}
	deferred, problems := checkWithImagesOptions(workflows, nil, res,
		checkOptions{perJobImageErrors: true, deferWorkflowInvariants: true})
	if len(problems) > 0 {
		t.Fatalf("deferred resolution problems: %v", problems)
	}
	for _, job := range deferred[0].Jobs {
		if job.CallError != "" || job.Pages == nil {
			t.Fatalf("deferred job %s = %+v, want unvalidated resolved job", job.ID, job)
		}
	}
	ValidateWorkflowInvariants(deferred[0], map[string]bool{"first": true})
	for _, job := range deferred[0].Jobs {
		if job.CallError != "" {
			t.Fatalf("job %s was skipped despite runtime skip of first: %q", job.ID, job.CallError)
		}
	}

	// Without the runtime skip the pages collision still skips one of the two.
	checked, problems := checkWithImagesOptions(workflows, nil, res, checkOptions{perJobImageErrors: true})
	if len(problems) > 0 {
		t.Fatalf("per-job resolution problems: %v", problems)
	}
	if checked[0].Jobs[1].CallError == "" {
		t.Fatalf("pages collision did not skip second job: %+v", checked[0].Jobs)
	}
}

func TestReusableWorkflowDefaultNameUsesCallerJobID(t *testing.T) {
	t.Parallel()
	called := strings.Replace(calledWorkflow("#!/bin/sh\n"), "    name: Review the change\n", "", 1)
	files := []LibraryFile{
		{Path: ".vole/workflows/reviewer.yaml", Content: []byte(called), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
	}
	res := callResolver{files: map[string][]LibraryFile{callCommitA: files}}
	caller := `version: 1
jobs:
  caller-review:
    uses: factory/.vole/workflows/reviewer.yaml@` + callCommitA + `
    secrets:
      DEEPSEEK_API_KEY: KEY
`
	wfs, problems := CheckWithResolver(map[string]string{
		".vole/workflows/caller.yaml": caller,
	}, res)
	if len(problems) > 0 {
		t.Fatalf("resolution problems: %v", problems)
	}
	job := wfs[0].Jobs[0]
	if job.ID != "caller-review" || job.Name != "caller-review" {
		t.Fatalf("default name = %q for job %q, want the caller job id", job.Name, job.ID)
	}
	if job.NameSet {
		t.Fatal("a default name should not be marked as explicitly declared")
	}
}

func TestReusableWorkflowPreReceiveAcceptsUnresolvedSyntax(t *testing.T) {
	t.Parallel()
	_, problems := checkWithImages(
		map[string]string{".vole/workflows/ci.yaml": callerWorkflow(callCommitA, "")},
		nil, nil, true)
	if len(problems) > 0 {
		t.Fatalf("valid uses syntax rejected at push: %v", problems)
	}
	_, problems = checkWithImages(
		map[string]string{".vole/workflows/caller.yaml": callerWorkflow("main", "")},
		nil, nil, true)
	if len(problems) == 0 {
		t.Fatal("mutable uses ref accepted at push")
	}
}

func TestLibraryMaterializationIsReadOnlyAndPreservesExecutableBits(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "library")
	files := []LibraryFile{
		{Path: ".vole/agents/review.sh", Content: []byte("#!/bin/sh\necho hi\n"), Mode: LibraryFileExec},
		{Path: ".vole/workflows/reviewer.yaml", Content: []byte("version: 1\n"), Mode: LibraryFileMode},
	}
	if err := MaterializeLibrary(dir, files); err != nil {
		t.Fatalf("materialize: %v", err)
	}
	t.Cleanup(func() { _ = RemoveLibrary(dir) })
	script, err := os.Stat(filepath.Join(dir, ".vole/agents/review.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if script.Mode().Perm()&0o111 == 0 || script.Mode().Perm()&0o222 != 0 {
		t.Fatalf("script mode = %o, want executable read-only", script.Mode().Perm())
	}
	wf, err := os.Stat(filepath.Join(dir, ".vole/workflows/reviewer.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if wf.Mode().Perm()&0o222 != 0 {
		t.Fatalf("workflow mode = %o, want read-only", wf.Mode().Perm())
	}
	info, err := os.Stat(filepath.Join(dir, ".vole"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("directory mode = %o, want read-only", info.Mode().Perm())
	}
	if err := RemoveLibrary(dir); err != nil {
		t.Fatalf("remove read-only library: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("library directory survived cleanup: %v", err)
	}
}

func TestLibraryPathAndLimitValidation(t *testing.T) {
	t.Parallel()
	for _, good := range []string{
		".vole/agents/review.sh", ".vole/console.sh", ".vole/nul-helpers.sh",
		".vole/agents/COM10.sh", ".vole/a.b", ".vole/agents/i.sh",
		".vole/a_b-c.d",
	} {
		if err := ValidateLibraryPath(good); err != nil {
			t.Errorf("valid path %q rejected: %v", good, err)
		}
	}
	for _, bad := range []string{
		"", ".vole/../escape", ".vole/agents/../../escape", "/etc/passwd", "README.md",
		".vole/.git/config", ".vole/.GIT/config", ".vole/.Git/config",
		".vole/agents/.gIt/HEAD", ".vole/a\x00b", ".vole/a\nb",
		".vole\\agents\\x", ".vole/agents/",
		".vole/C:/x", ".vole/a:b", ".vole/agents/\xff.sh",
		".vole/agents/\u0131.sh", ".vole/agents/caf\u00e9.sh",
		".vole/cafe\u0301.sh", ".vole/agents/COM\u00b9", ".vole/LPT\u00b2",
		".vole/CON", ".vole/con.txt", ".vole/sub/NUL", ".vole/prn.yaml", ".vole/AUX",
		".vole/COM1", ".vole/sub/LPT9.log", ".vole/CONIN$", ".vole/trailing.",
		".vole/trailing ", ".vole/dir./file.sh", ".vole/dir /file.sh",
		".vole/a b", ".vole/a$b", ".vole/a*b", ".vole/a?b", ".vole/a\"b",
		".vole/a<b", ".vole/a>b", ".vole/a|b",
	} {
		if err := ValidateLibraryPath(bad); err == nil {
			t.Errorf("accepted library path %q", bad)
		}
	}
	tooMany := make([]LibraryFile, MaxLibraryFiles+1)
	for i := range tooMany {
		tooMany[i] = LibraryFile{Path: ".vole/f" + strings.Repeat("x", i+1), Mode: LibraryFileMode}
	}
	if _, err := ValidateLibraryFiles(tooMany); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("too many files error = %v", err)
	}
	tooBig := []LibraryFile{{Path: ".vole/big", Content: make([]byte, MaxLibraryBytes+1), Mode: LibraryFileMode}}
	if _, err := ValidateLibraryFiles(tooBig); err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("too many bytes error = %v", err)
	}
}

func TestLibraryPathLengthBoundaries(t *testing.T) {
	t.Parallel()
	prefix := ".vole/"
	maxPath := prefix + strings.Repeat("a", MaxLibraryPathBytes-len(prefix))
	if len(maxPath) != MaxLibraryPathBytes {
		t.Fatalf("max path length = %d, want %d", len(maxPath), MaxLibraryPathBytes)
	}
	if err := ValidateLibraryPath(maxPath); err != nil {
		t.Fatalf("path at total boundary rejected: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "library")
	if err := MaterializeLibrary(dir, []LibraryFile{{Path: maxPath, Content: []byte("x"), Mode: LibraryFileMode}}); err != nil {
		t.Fatalf("materialize path at total boundary: %v", err)
	}
	if err := RemoveLibrary(dir); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	// Nested components each stay below both bounds while the total sits at the limit.
	nested := ".vole/" + strings.Repeat("a", 110) + "/" + strings.Repeat("b", MaxLibraryPathBytes-len(prefix)-111)
	if err := ValidateLibraryPath(nested); err != nil {
		t.Fatalf("nested path at total boundary rejected: %v", err)
	}
	overTotal := prefix + strings.Repeat("a", MaxLibraryPathBytes-len(prefix)+1)
	if err := ValidateLibraryPath(overTotal); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("path over total boundary error = %v, want limit", err)
	}
	// A component over 255 bytes is reported as a component failure even though
	// the total path is also over its own bound.
	overComponent := prefix + strings.Repeat("a", MaxLibraryPathComponentBytes+1)
	if err := ValidateLibraryPath(overComponent); err == nil || !strings.Contains(err.Error(), "component") {
		t.Fatalf("path with overlong component error = %v, want component", err)
	}
	exactComponent := prefix + strings.Repeat("a", MaxLibraryPathComponentBytes)
	if err := ValidateLibraryPath(exactComponent); err == nil || strings.Contains(err.Error(), "component") || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("path with component exactly at component limit error = %v, want total limit", err)
	}

	cases := []struct {
		name string
		path string
		want string
	}{
		{"overlong total", overTotal, "limit"},
		{"overlong component", overComponent, "component"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := []LibraryFile{{Path: tc.path, Content: []byte("x"), Mode: LibraryFileMode}}
			if _, err := ValidateLibraryFiles(files); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateLibraryFiles error = %v, want %q", err, tc.want)
			}
			dir := filepath.Join(t.TempDir(), "library")
			if err := MaterializeLibrary(dir, files); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("MaterializeLibrary error = %v, want %q", err, tc.want)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("overlong library was partially materialized: %v", err)
			}
		})
	}
}

func TestLibraryRejectsAliasingPaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		files []LibraryFile
	}{
		{"case file collision", []LibraryFile{
			{Path: ".vole/agents/Review.sh", Content: []byte("a"), Mode: LibraryFileMode},
			{Path: ".vole/agents/review.sh", Content: []byte("b"), Mode: LibraryFileMode},
		}},
		{"ASCII i/I file collision", []LibraryFile{
			{Path: ".vole/agents/i.sh", Content: []byte("a"), Mode: LibraryFileMode},
			{Path: ".vole/agents/I.sh", Content: []byte("b"), Mode: LibraryFileMode},
		}},
		{"case directory collision", []LibraryFile{
			{Path: ".vole/Agents/review.sh", Content: []byte("a"), Mode: LibraryFileMode},
			{Path: ".vole/agents/other.sh", Content: []byte("b"), Mode: LibraryFileMode},
		}},
		{"file collides with directory ancestor", []LibraryFile{
			{Path: ".vole/Agents", Content: []byte("a"), Mode: LibraryFileMode},
			{Path: ".vole/agents/review.sh", Content: []byte("b"), Mode: LibraryFileMode},
		}},
		{"file collides with directory descendant", []LibraryFile{
			{Path: ".vole/agents/review.sh", Content: []byte("a"), Mode: LibraryFileMode},
			{Path: ".vole/Agents", Content: []byte("b"), Mode: LibraryFileMode},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ValidateLibraryFiles(tc.files); err == nil || !strings.Contains(err.Error(), "collide") {
				t.Fatalf("ValidateLibraryFiles error = %v, want collision", err)
			}
			dir := filepath.Join(t.TempDir(), "library")
			if err := MaterializeLibrary(dir, tc.files); err == nil || !strings.Contains(err.Error(), "collide") {
				t.Fatalf("MaterializeLibrary error = %v, want collision", err)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("colliding library was partially materialized: %v", err)
			}
		})
	}
}

func TestLibraryRejectsNonPortablePathsBeforeMaterialization(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		path string
		want string
	}{
		{"non-ASCII file", ".vole/agents/caf\u00e9.sh", "ASCII"},
		{"dotless i", ".vole/agents/\u0131.sh", "ASCII"},
		{"case variant git metadata", ".vole/.GIT/config", "git metadata"},
		{"trailing dot component", ".vole/dir./file.sh", "dot or space"},
		{"trailing space component", ".vole/dir /file.sh", "dot or space"},
		{"non-allowlisted character", ".vole/agents/a$b.sh", "allowlist"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := []LibraryFile{{Path: tc.path, Content: []byte("x"), Mode: LibraryFileMode}}
			if _, err := ValidateLibraryFiles(files); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateLibraryFiles error = %v, want %q", err, tc.want)
			}
			dir := filepath.Join(t.TempDir(), "library")
			if err := MaterializeLibrary(dir, files); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("MaterializeLibrary error = %v, want %q", err, tc.want)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("rejected library was partially materialized: %v", err)
			}
		})
	}
}

func TestLegacyWorkflowStillHasNoLibraryFields(t *testing.T) {
	t.Parallel()
	wfs, problems := CheckWithImages(map[string]string{
		".vole/workflows/ci.yaml": "version: 1\njobs:\n  test:\n    image-file: go\n    guest: linux-amd64\n    steps:\n      - run: true\n",
	}, map[string]string{".vole/images/go.yaml": validScratchImage})
	if len(problems) > 0 {
		t.Fatalf("local workflow problems: %v", problems)
	}
	job := wfs[0].Jobs[0]
	if job.Library != nil || job.SecretSources != nil || job.InputValues != nil ||
		job.Uses != nil || job.CallError != "" {
		t.Fatalf("legacy job gained reusable workflow fields: %+v", job)
	}
}

func TestReusableWorkflowSubstitutionRevalidatesWorkflowInvariants(t *testing.T) {
	t.Parallel()
	verifyImage := strings.Replace(validScratchImage, "name: go", "name: verify", 1)
	images := map[string]string{".vole/images/verify.yaml": verifyImage}
	withPages := strings.Replace(calledWorkflow("#!/bin/sh\n"),
		"    steps:\n", "    pages:\n      path: dist\n    steps:\n", 1)
	withArtifact := strings.Replace(calledWorkflow("#!/bin/sh\n"),
		"    steps:\n", "    artifacts:\n      - name: report\n        path: report.txt\n    steps:\n", 1)

	cases := []struct {
		name       string
		called     string
		callerJobs string
		want       string
	}{
		{
			name:   "pages collision",
			called: withPages,
			callerJobs: `  site:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo site
    pages:
      path: site
`,
			want: "only one job per workflow may publish the site",
		},
		{
			name:   "named artifact collision",
			called: withArtifact,
			callerJobs: `  build:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo build
    artifacts:
      - name: report
        path: report.txt
`,
			want: "named artifacts are unique in a workflow",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := []LibraryFile{
				{Path: ".vole/workflows/reviewer.yaml", Content: []byte(tc.called), Mode: LibraryFileMode},
				{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
			}
			res := callResolver{files: map[string][]LibraryFile{callCommitA: files}}
			caller := `version: 1
on:
  change-request:
    types: [opened]
jobs:
  review:
    uses: factory/.vole/workflows/reviewer.yaml@` + callCommitA + `
    secrets:
      DEEPSEEK_API_KEY: KEY
` + tc.callerJobs
			workflows := map[string]string{".vole/workflows/caller.yaml": caller}
			if _, problems := CheckWithImagesAndResolver(workflows, images, res); len(problems) == 0 ||
				!strings.Contains(strings.Join(problems, "\n"), tc.want) {
				t.Fatalf("CheckWithImagesAndResolver problems = %v, want %q", problems, tc.want)
			}

			// Queue-time resolution keeps failures per job: the conflicting caller
			// job is skipped rather than suppressing the unrelated local job.
			wfs, problems := checkWithImagesOptions(workflows, images, res, checkOptions{perJobImageErrors: true})
			if len(problems) > 0 {
				t.Fatalf("per-job resolution problems leaked: %v", problems)
			}
			skipped, runnable := 0, 0
			for _, job := range wfs[0].Jobs {
				if job.SkipError() != "" {
					skipped++
					if !strings.Contains(job.SkipError(), tc.want) {
						t.Fatalf("job %s skip error = %q, want %q", job.ID, job.SkipError(), tc.want)
					}
				} else {
					runnable++
				}
			}
			if skipped != 1 || runnable != 1 {
				t.Fatalf("skipped = %d runnable = %d, want one skipped and one runnable: %+v",
					skipped, runnable, wfs[0].Jobs)
			}
		})
	}
}
