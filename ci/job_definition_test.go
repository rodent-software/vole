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
job:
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
    uses: factory/.vole/jobs/reviewer.yaml@` + ref + `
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
		{Path: ".vole/jobs/reviewer.yaml", Content: []byte(calledWorkflow(script)), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
		{Path: ".vole/agents/review.sh", Content: []byte(script), Mode: LibraryFileExec},
	}
}

func TestJobDefinitionResolvesInputsSecretsImageAndLibrary(t *testing.T) {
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
	if job.JobDefinition == nil {
		t.Fatal("library pin missing")
	}
	wantCalled := calledWorkflow(scriptA)
	if job.JobDefinition.Repo != "factory" || job.JobDefinition.Path != ".vole/jobs/reviewer.yaml" ||
		job.JobDefinition.Ref != callCommitA ||
		job.JobDefinition.DefinitionSHA != GitBlobSHA([]byte(wantCalled)) ||
		job.JobDefinition.DefinitionDigest != ContentDigest([]byte(wantCalled)) ||
		job.JobDefinition.Digest != LibraryDigest(filesA) || len(job.JobDefinition.Files) != 3 {
		t.Fatalf("library pin = %+v", job.JobDefinition)
	}
	if job.Uses != nil || job.With != nil || job.SecretMapping != nil || job.DefinitionError != "" {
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
	if jobB.JobDefinition.Digest == job.JobDefinition.Digest ||
		scriptAOf(jobB.JobDefinition.Files) != scriptB || scriptAOf(job.JobDefinition.Files) != scriptA ||
		jobB.JobDefinition.Ref != callCommitB {
		t.Fatalf("commit B did not pin its own bytes: %+v", jobB.JobDefinition)
	}
}

// A shared job definition names the job's behavior, not the deployment's bot
// account. The caller's acts-as wins whether or not the definition names one,
// and a definition without acts-as is valid when the caller supplies it.
func TestCallerActsAsOverridesJobDefinition(t *testing.T) {
	t.Parallel()
	withDefault := calledWorkflow("#!/bin/sh\n")
	withoutDefault := strings.Replace(withDefault, "  acts-as: rodent-reviewer\n", "", 1)
	if withoutDefault == withDefault {
		t.Fatal("fixture did not contain the expected acts-as line")
	}
	for name, definition := range map[string]string{
		"definition has default":    withDefault,
		"definition has no default": withoutDefault,
	} {
		t.Run(name, func(t *testing.T) {
			files := []LibraryFile{
				{Path: ".vole/jobs/reviewer.yaml", Content: []byte(definition), Mode: LibraryFileMode},
				{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
			}
			res := callResolver{files: map[string][]LibraryFile{callCommitA: files}}
			wfs, problems := CheckWithResolver(map[string]string{
				".vole/workflows/review.yaml": callerWorkflow(callCommitA, "    acts-as: coding-agent\n"),
			}, res)
			if len(problems) > 0 {
				t.Fatalf("problems: %v", problems)
			}
			if got := wfs[0].Jobs[0].Bot; got != "coding-agent" {
				t.Fatalf("resolved acts-as = %q, want coding-agent", got)
			}
		})
	}
}

func TestJobDefinitionSyntaxValidation(t *testing.T) {
	t.Parallel()
	validCalled := calledWorkflow("#!/bin/sh\n")
	validFiles := []LibraryFile{
		{Path: ".vole/jobs/reviewer.yaml", Content: []byte(validCalled), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
	}
	res := callResolver{files: map[string][]LibraryFile{callCommitA: validFiles}}

	parseCases := []struct {
		name string
		src  string
		want string
	}{
		{"unsupported ref namespace", callerWorkflow("refs/remotes/origin/main", ""), "not a supported ref"},
		{"bad branch ref", callerWorkflow("refs/heads/foo.lock", ""), "not a valid branch ref"},
		{"short sha", callerWorkflow("abcdef01", ""), "immutable full-length commit SHA"},
		{"uppercase sha", callerWorkflow(strings.ToUpper(callCommitA), ""), "immutable full-length commit SHA"},
		{"url", "version: 1\njobs:\n  review:\n    uses: https://example.test/factory/.vole/jobs/r.yaml@" + callCommitA + "\n", "not a shared job definition reference"},
		{"traversal repo", "version: 1\njobs:\n  review:\n    uses: ../factory/.vole/jobs/r.yaml@" + callCommitA + "\n", "not a shared job definition reference"},
		{"traversal path", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/../r.yaml@" + callCommitA + "\n", "not a shared job definition reference"},
		{"subdirectory", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/sub/r.yaml@" + callCommitA + "\n", "directly under"},
		{"old workflow path", "version: 1\njobs:\n  review:\n    uses: factory/.vole/workflows/reviewer.yaml@" + callCommitA + "\n", ".vole/jobs"},
		{"malformed repo", "version: 1\njobs:\n  review:\n    uses: Factory/.vole/workflows/r.yaml@" + callCommitA + "\n", "repository name"},
		{"non-ASCII workflow path", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/caf\u00e9.yaml@" + callCommitA + "\n", "ASCII-only"},
		{"non-portable workflow path", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/review$1.yaml@" + callCommitA + "\n", "character a job definition path cannot contain"},
		{"missing uses", "version: 1\njobs:\n  review:\n    uses:\n", "shared job definition reference is required"},
		{"caller steps", callerWorkflow(callCommitA, "    steps:\n      - run: true\n"), "may not declare steps"},
		{"caller image", callerWorkflow(callCommitA, "    image-file: go\n    guest: linux-amd64\n"), "may not declare image-file"},
		{"caller runs-on", callerWorkflow(callCommitA, "    runs-on: linux\n"), "may not declare runs-on"},
		{"caller needs", callerWorkflow(callCommitA, "    needs: [review]\n"), "may not declare needs"},
		{"caller description", callerWorkflow(callCommitA, "    description: nope\n"), "may not declare description"},
		{"caller bad acts-as", callerWorkflow(callCommitA, "    acts-as: Coding-Agent\n"), "acts-as"},
		{"caller secrets list", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/r.yaml@" + callCommitA + "\n    secrets: [KEY]\n", "must map secrets"},
		{"caller unknown key", callerWorkflow(callCommitA, "    unknown-key: x\n"), "not a known key"},
		{"caller with expression", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/r.yaml@" + callCommitA + "\n    with:\n      model:\n        nested: x\n", "literal string"},
		{"caller secret bad name", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/r.yaml@" + callCommitA + "\n    secrets:\n      KEY: lower\n", "secret name"},
		{"caller reserved env secret", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/r.yaml@" + callCommitA + "\n    secrets:\n      VOLE_LIBRARY_ROOT: KEY\n", "set by the runner"},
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

	// Shared job definition root fields and the single-job restrictions are validated
	// when the definition is parsed.
	definitionCases := []struct {
		name string
		src  string
		want string
	}{
		{"old callable workflow", "version: 1\non:\n  workflow-call:\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n", ".vole/jobs"},
		{"other trigger", "version: 1\non:\n  push:\n    branches: [main]\njob:\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "on is not allowed"},
		{"root jobs map", "version: 1\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n", "declare the single job under job"},
		{"top concurrency", "version: 1\nconcurrency:\n  group: [workflow]\njob:\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "concurrency is not allowed"},
		{"job concurrency", "version: 1\njob:\n  concurrency:\n    group: [job]\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "may not declare concurrency"},
		{"merge key concurrency", "version: 1\njob:\n  <<: {concurrency: {group: [job]}}\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "may not declare concurrency"},
		{"merge key uses", "version: 1\njob:\n  <<: {uses: factory/.vole/jobs/other.yaml@" + callCommitA + "}\n", "may not"},
		{"merge key with", "version: 1\njob:\n  <<: {with: {model: x}}\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "only a job using uses"},
		{"nested uses", "version: 1\njob:\n  uses: factory/.vole/jobs/other.yaml@" + callCommitA + "\n", "may not call another shared job definition"},
		{"nested with", "version: 1\njob:\n  with:\n    model: x\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "only a job using uses"},
		{"undeclared job secret", "version: 1\nsecrets:\n  DECLARED:\n    required: false\njob:\n  image-file: agent\n  guest: linux-amd64\n  secrets: [UNDECLARED]\n  steps:\n    - run: true\n", "not declared under secrets"},
		{"reserved env", "version: 1\njob:\n  image-file: agent\n  guest: linux-amd64\n  env:\n    VOLE_LIBRARY_ROOT: /tmp/x\n  steps:\n    - run: true\n", "cannot be replaced"},
		{"reserved library commit", "version: 1\njob:\n  image-file: agent\n  guest: linux-amd64\n  env:\n    VOLE_LIBRARY_COMMIT: main\n  steps:\n    - run: true\n", "cannot be replaced"},
		{"bad definition secret name", "version: 1\nsecrets:\n  lower:\n    required: true\njob:\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "secret name"},
		{"unknown secret field", "version: 1\nsecrets:\n  KEY:\n    foo: bar\njob:\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "not a known key"},
		{"missing version", "job:\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "version is required"},
		{"missing job", "version: 1\nname: No job\n", "job is required"},
		{"unknown root key", "version: 1\nextra: thing\njob:\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "not a known key"},
		{"duplicate job wrapper", "version: 1\njob:\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\njob:\n  image-file: agent\n  guest: linux-amd64\n  steps:\n    - run: true\n", "specified more than once"},
	}
	for _, tc := range definitionCases {
		t.Run("definition "+tc.name, func(t *testing.T) {
			_, problems := ParseJobDefinition(".vole/jobs/called.yaml", tc.src)
			if len(problems) == 0 {
				t.Fatalf("accepted invalid job definition:\n%s", tc.src)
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
		{"unknown input", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/reviewer.yaml@" + callCommitA + "\n    with:\n      nope: x\n    secrets:\n      DEEPSEEK_API_KEY: KEY\n", "not a declared input"},
		{"missing required input", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/reviewer.yaml@" + callCommitA + "\n", "required secret is missing"},
		{"missing required declared input", "", ""},
		{"bad input type", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/reviewer.yaml@" + callCommitA + "\n    with:\n      dry-run: maybe\n    secrets:\n      DEEPSEEK_API_KEY: KEY\n", "not true or false"},
		{"unknown secret", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/reviewer.yaml@" + callCommitA + "\n    secrets:\n      DEEPSEEK_API_KEY: KEY\n      EXTRA: SOURCE\n", "not declared under secrets"},
		{"missing required secret", "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/reviewer.yaml@" + callCommitA + "\n", "required secret is missing"},
	}
	resolutionCases[2].src = "version: 1\njobs:\n  review:\n    uses: factory/.vole/jobs/needs.yaml@" + callCommitA + "\n"
	resolutionCases[2].want = "needed is required"
	needsFiles := []LibraryFile{
		{Path: ".vole/jobs/needs.yaml", Content: []byte(`version: 1
inputs:
  needed:
    type: string
    required: true
job:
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

func TestJobDefinitionRejectsBadLibraryDefinitionAndMissingImage(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		files []LibraryFile
		want  string
	}{
		{"missing workflow", []LibraryFile{{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode}}, "does not exist at commit"},
		{"missing job", []LibraryFile{{Path: ".vole/jobs/reviewer.yaml", Content: []byte("version: 1\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n"), Mode: LibraryFileMode}, {Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode}}, ".vole/jobs"},
		{"missing image", []LibraryFile{{Path: ".vole/jobs/reviewer.yaml", Content: []byte(calledWorkflow("x")), Mode: LibraryFileMode}}, "has no .vole/images/agent.yaml"},
		{"guest mismatch", []LibraryFile{{Path: ".vole/jobs/reviewer.yaml", Content: []byte(strings.Replace(calledWorkflow("x"), "guest: linux-amd64", "guest: linux-arm64", 1)), Mode: LibraryFileMode}, {Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode}}, "does not match"},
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

func TestJobDefinitionFailureSkipsOnlyAffectedJobAndDependents(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		".vole/workflows/ci.yaml": `version: 1
jobs:
  local:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo local
  shared:
    uses: factory/.vole/jobs/reviewer.yaml@` + callCommitA + `
  dependent:
    needs: [shared]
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
	if jobs["shared"].DefinitionError == "" || jobs["shared"].ImageError != "" {
		t.Fatalf("shared job error = %+v", jobs["shared"])
	}
	if !strings.Contains(jobs["dependent"].DefinitionError, "dependency shared was skipped") ||
		!strings.Contains(jobs["chained"].DefinitionError, "dependency dependent was skipped") {
		t.Fatalf("dependent errors = %+v / %+v", jobs["dependent"], jobs["chained"])
	}
}

func TestJobDefinitionPropagatesResolutionFailuresBeforeInvariants(t *testing.T) {
	t.Parallel()
	withPages := strings.Replace(calledWorkflow("#!/bin/sh\n"),
		"  steps:\n", "  pages:\n    path: dist\n  steps:\n", 1)
	library := []LibraryFile{
		{Path: ".vole/jobs/reviewer.yaml", Content: []byte(withPages), Mode: LibraryFileMode},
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
    uses: factory/.vole/jobs/reviewer.yaml@` + callCommitA + `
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
	if jobs["c"].DefinitionError != "" || jobs["c"].Pages == nil {
		t.Fatalf("independent called job c was suppressed: %+v", jobs["c"])
	}
}

func TestValidateWorkflowInvariantsIgnoresRuntimeSkippedJobs(t *testing.T) {
	t.Parallel()
	withPages := strings.Replace(calledWorkflow("#!/bin/sh\n"),
		"  steps:\n", "  pages:\n    path: dist\n  steps:\n", 1)
	files := []LibraryFile{
		{Path: ".vole/jobs/reviewer.yaml", Content: []byte(withPages), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
	}
	res := callResolver{files: map[string][]LibraryFile{callCommitA: files}}
	caller := `version: 1
jobs:
  first:
    uses: factory/.vole/jobs/reviewer.yaml@` + callCommitA + `
    secrets:
      DEEPSEEK_API_KEY: KEY
  second:
    uses: factory/.vole/jobs/reviewer.yaml@` + callCommitA + `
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
		if job.DefinitionError != "" || job.Pages == nil {
			t.Fatalf("deferred job %s = %+v, want unvalidated resolved job", job.ID, job)
		}
	}
	ValidateWorkflowInvariants(deferred[0], map[string]bool{"first": true})
	for _, job := range deferred[0].Jobs {
		if job.DefinitionError != "" {
			t.Fatalf("job %s was skipped despite runtime skip of first: %q", job.ID, job.DefinitionError)
		}
	}

	// Without the runtime skip the pages collision still skips one of the two.
	checked, problems := checkWithImagesOptions(workflows, nil, res, checkOptions{perJobImageErrors: true})
	if len(problems) > 0 {
		t.Fatalf("per-job resolution problems: %v", problems)
	}
	if checked[0].Jobs[1].DefinitionError == "" {
		t.Fatalf("pages collision did not skip second job: %+v", checked[0].Jobs)
	}
}

func TestJobDefinitionPerJobIgnoresUnusedBrokenRemoteImage(t *testing.T) {
	t.Parallel()
	definition := `version: 1
job:
  guest: linux-amd64
  image-file:
    repo: factory
    path: .vole/images/broken.yaml
    ref: ` + callCommitA + `
  steps:
    - run: true
`
	verifyImage := strings.Replace(validScratchImage, "name: go", "name: verify", 1)
	images := map[string]string{".vole/images/verify.yaml": verifyImage}
	files := map[string]string{
		".vole/jobs/broken.yaml": definition,
		".vole/workflows/ci.yaml": `version: 1
jobs:
  local:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo local
`,
		".vole/workflows/used.yaml": `version: 1
jobs:
  call:
    uses: factory/.vole/jobs/broken.yaml@` + callCommitA + `
`,
	}
	library := []LibraryFile{
		{Path: ".vole/jobs/broken.yaml", Content: []byte(definition), Mode: LibraryFileMode},
	}
	broken := ImageResolverFunc(func(string, string, string) (string, error) {
		return "", errString("image source is not accessible")
	})
	res := callResolver{
		files: map[string][]LibraryFile{callCommitA: library},
		image: broken,
	}
	wfs, problems := checkWithImagesOptions(files, images, res, checkOptions{perJobImageErrors: true})
	if len(problems) > 0 {
		t.Fatalf("unused broken job definition leaked a global problem: %v", problems)
	}
	byPath := map[string]*Workflow{}
	for _, wf := range wfs {
		byPath[wf.Path] = wf
	}
	local := byPath[".vole/workflows/ci.yaml"]
	if local == nil || len(local.Jobs) != 1 {
		t.Fatalf("unrelated workflow = %+v", local)
	}
	if job := local.Jobs[0]; job.SkipError() != "" || job.ImageSHA == "" {
		t.Fatalf("unrelated local job was suppressed: %+v", job)
	}
	used := byPath[".vole/workflows/used.yaml"]
	if used == nil || len(used.Jobs) != 1 {
		t.Fatalf("workflow using broken definition = %+v", used)
	}
	if !strings.Contains(used.Jobs[0].DefinitionError, "not accessible") {
		t.Fatalf("used broken definition error = %+v", used.Jobs[0])
	}

	// Non-per-job checks still report the broken unused definition globally.
	_, problems = CheckWithImagesAndResolver(files, images, res)
	if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), ".vole/jobs/broken.yaml") {
		t.Fatalf("workflow check problems = %v, want the broken definition file", problems)
	}
}

func TestJobDefinitionDefaultNameUsesCallerJobID(t *testing.T) {
	t.Parallel()
	called := strings.Replace(calledWorkflow("#!/bin/sh\n"), "  name: Review the change\n", "", 1)
	files := []LibraryFile{
		{Path: ".vole/jobs/reviewer.yaml", Content: []byte(called), Mode: LibraryFileMode},
		{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
	}
	res := callResolver{files: map[string][]LibraryFile{callCommitA: files}}
	caller := `version: 1
jobs:
  caller-review:
    uses: factory/.vole/jobs/reviewer.yaml@` + callCommitA + `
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

func TestJobDefinitionPreReceiveAcceptsUnresolvedSyntax(t *testing.T) {
	t.Parallel()
	_, problems := checkWithImages(
		map[string]string{".vole/workflows/ci.yaml": callerWorkflow(callCommitA, "")},
		nil, nil, true)
	if len(problems) > 0 {
		t.Fatalf("valid uses syntax rejected at push: %v", problems)
	}
	for _, ref := range []string{"refs/heads/main", "refs/tags/v1.2.3", "main", "v1.2.3"} {
		_, problems = checkWithImages(
			map[string]string{".vole/workflows/caller.yaml": callerWorkflow(ref, "")},
			nil, nil, true)
		if len(problems) > 0 {
			t.Fatalf("valid uses ref %q rejected at push: %v", ref, problems)
		}
	}
	_, problems = checkWithImages(
		map[string]string{".vole/workflows/caller.yaml": callerWorkflow("abcdef01", "")},
		nil, nil, true)
	if len(problems) == 0 {
		t.Fatal("short SHA uses ref accepted at push")
	}
}

func TestLibraryMaterializationIsReadOnlyAndPreservesExecutableBits(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "library")
	files := []LibraryFile{
		{Path: ".vole/agents/review.sh", Content: []byte("#!/bin/sh\necho hi\n"), Mode: LibraryFileExec},
		{Path: ".vole/jobs/reviewer.yaml", Content: []byte("version: 1\n"), Mode: LibraryFileMode},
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
	wf, err := os.Stat(filepath.Join(dir, ".vole/jobs/reviewer.yaml"))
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
	if job.JobDefinition != nil || job.SecretSources != nil || job.InputValues != nil ||
		job.Uses != nil || job.DefinitionError != "" {
		t.Fatalf("legacy job gained job definition fields: %+v", job)
	}
}

func TestJobDefinitionSubstitutionRevalidatesWorkflowInvariants(t *testing.T) {
	t.Parallel()
	verifyImage := strings.Replace(validScratchImage, "name: go", "name: verify", 1)
	images := map[string]string{".vole/images/verify.yaml": verifyImage}
	withPages := strings.Replace(calledWorkflow("#!/bin/sh\n"),
		"  steps:\n", "  pages:\n    path: dist\n  steps:\n", 1)
	withArtifact := strings.Replace(calledWorkflow("#!/bin/sh\n"),
		"  steps:\n", "  artifacts:\n    - name: report\n      path: report.txt\n  steps:\n", 1)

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
				{Path: ".vole/jobs/reviewer.yaml", Content: []byte(tc.called), Mode: LibraryFileMode},
				{Path: ".vole/images/agent.yaml", Content: []byte(calledLibraryImage), Mode: LibraryFileMode},
			}
			res := callResolver{files: map[string][]LibraryFile{callCommitA: files}}
			caller := `version: 1
on:
  change-request:
    types: [opened]
jobs:
  review:
    uses: factory/.vole/jobs/reviewer.yaml@` + callCommitA + `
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

func TestOldCallableWorkflowIsRejectedPointingToJobDefinitions(t *testing.T) {
	t.Parallel()
	_, problems := Parse(".vole/workflows/old.yaml", `version: 1
on:
  workflow-call:
    inputs:
      model:
        type: string
jobs:
  review:
    image-file: agent
    guest: linux-amd64
    steps:
      - run: true
`)
	if len(problems) == 0 {
		t.Fatal("old callable workflow was accepted")
	}
	if joined := strings.Join(problems, "\n"); !strings.Contains(joined, ".vole/jobs") {
		t.Fatalf("problems = %v, want a pointer to .vole/jobs", problems)
	}
}

func TestCheckWithImagesValidatesSharedJobDefinitions(t *testing.T) {
	t.Parallel()
	images := map[string]string{".vole/images/agent.yaml": calledLibraryImage}
	valid := calledWorkflow("#!/bin/sh\n")

	if _, problems := CheckWithImages(map[string]string{".vole/jobs/reviewer.yaml": valid}, images); len(problems) > 0 {
		t.Fatalf("valid job definition rejected: %v", problems)
	}

	// An old callable workflow under .vole/jobs points at the new shape.
	oldCallable := "version: 1\non:\n  workflow-call:\njobs:\n  review:\n    image-file: agent\n    guest: linux-amd64\n    steps:\n      - run: true\n"
	if _, problems := CheckWithImages(map[string]string{".vole/jobs/reviewer.yaml": oldCallable}, images); len(problems) == 0 ||
		!strings.Contains(strings.Join(problems, "\n"), ".vole/jobs") {
		t.Fatalf("old callable definition problems = %v", problems)
	}

	// Nested paths and missing library images are rejected on the definition file.
	if _, problems := CheckWithImages(map[string]string{".vole/jobs/sub/reviewer.yaml": valid}, images); len(problems) == 0 ||
		!strings.Contains(strings.Join(problems, "\n"), "directly in .vole/jobs") {
		t.Fatalf("nested job definition problems = %v", problems)
	}
	if _, problems := CheckWithImages(map[string]string{".vole/jobs/reviewer.yaml": valid}, nil); len(problems) == 0 ||
		!strings.Contains(strings.Join(problems, "\n"), "has no .vole/images/agent.yaml") {
		t.Fatalf("missing library image problems = %v", problems)
	}
}

func TestParseJobDefinitionRootMetadataAndInputs(t *testing.T) {
	t.Parallel()
	def, problems := ParseJobDefinition(".vole/jobs/review.yaml", `version: 1
name: Review change
description: Review a change request.
inputs:
  model:
    type: string
    default: deepseek/deepseek-flash
  dry-run:
    type: boolean
    default: "false"
secrets:
  API_KEY:
    required: true
job:
  name: Review the change
  guest: linux-amd64
  image-file: agent
  secrets: [API_KEY]
  steps:
    - run: true
`)
	if len(problems) > 0 {
		t.Fatalf("valid job definition rejected: %v", problems)
	}
	if def.Name != "Review change" || def.Description != "Review a change request." ||
		def.Secrets["API_KEY"].Required != true || def.Job.Name != "Review the change" ||
		def.Job.ImageFile != "agent" {
		t.Fatalf("parsed definition = %+v", def)
	}
	values, problems := def.ResolveInputs(map[string]string{"model": "custom-model"})
	if len(problems) > 0 {
		t.Fatalf("resolve inputs: %v", problems)
	}
	if values["model"] != "custom-model" || values["dry-run"] != "false" {
		t.Fatalf("resolved inputs = %v", values)
	}
}

func TestSharedJobDefinitionRemoteImageValidatedAgainstDefinitionFile(t *testing.T) {
	t.Parallel()
	definition := `version: 1
job:
  guest: linux-amd64
  image-file:
    repo: factory
    path: .vole/images/agent.yaml
    ref: ` + callCommitA + `
  steps:
    - run: true
`
	files := map[string]string{".vole/jobs/reviewer.yaml": definition}
	good := ImageResolverFunc(func(repo, imagePath, ref string) (string, error) {
		if repo != "factory" || imagePath != ".vole/images/agent.yaml" || ref != callCommitA {
			return "", errString("unexpected image source")
		}
		return calledLibraryImage, nil
	})
	if _, problems := CheckWithImagesAndResolver(files, nil, good); len(problems) > 0 {
		t.Fatalf("valid remote image in job definition rejected: %v", problems)
	}

	// The same definition-check path runs in a working tree for workflow check.
	root := t.TempDir()
	path := filepath.Join(root, ".vole", "jobs", "reviewer.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(definition), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, problems, err := CheckDirWithResolver(root, good); err != nil || len(problems) > 0 {
		t.Fatalf("CheckDirWithResolver valid def = %v, %v", problems, err)
	}

	// Private or missing sources fail against the definition file, not silently.
	private := ImageResolverFunc(func(string, string, string) (string, error) {
		return "", errString(`repository "factory" does not exist or is not accessible`)
	})
	for _, tc := range []struct {
		name string
		res  ImageResolver
		want string
	}{
		{"private source", private, "not accessible"},
		{"invalid image", ImageResolverFunc(func(string, string, string) (string, error) {
			return "version: v1alpha3\nname: wrong\nbootstrap: ubuntu-24.04.5-amd64\n", nil
		}), "must match the definition name"},
		{"wrong platform", ImageResolverFunc(func(string, string, string) (string, error) {
			arm := strings.Replace(calledLibraryImage, "platform: linux/amd64", "platform: linux/arm64", 1)
			return strings.Replace(arm, "ubuntu-24.04.5-amd64", "ubuntu-24.04.5-arm64", 1), nil
		}), "does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, problems, err := CheckDirWithResolver(root, tc.res)
			if err != nil || len(problems) == 0 {
				t.Fatalf("CheckDirWithResolver = %v, %v; want a problem", problems, err)
			}
			joined := strings.Join(problems, "\n")
			for _, want := range []string{".vole/jobs/reviewer.yaml", "job", tc.want} {
				if !strings.Contains(joined, want) {
					t.Fatalf("problems = %v, want %q", problems, want)
				}
			}
		})
	}

	// Without a resolver the definition is rejected unless the caller explicitly
	// allows unresolved remote syntax (pre-receive/At).
	if _, problems := CheckWithImages(files, nil); len(problems) == 0 ||
		!strings.Contains(strings.Join(problems, "\n"), "no repository resolver is configured") {
		t.Fatalf("unresolved definition image problems = %v", problems)
	}
	if _, problems := checkWithImages(files, nil, nil, true); len(problems) > 0 {
		t.Fatalf("pre-receive rejected valid remote image syntax in job definition: %v", problems)
	}
}

type pinnedCallResolver struct {
	files  map[string][]LibraryFile
	ref    string
	commit string
}

func (r pinnedCallResolver) ResolveLibrary(repo, ref string) ([]LibraryFile, error) {
	files, ok := r.files[r.ref]
	if !ok {
		return nil, errString("missing library")
	}
	return files, nil
}

func (r pinnedCallResolver) ResolveLibraryPin(repo, ref string) (LibraryResolution, error) {
	files, ok := r.files[r.ref]
	if !ok {
		return LibraryResolution{}, errString("missing library")
	}
	commit := r.commit
	if commit == "" {
		commit = callCommitA
	}
	return LibraryResolution{Files: files, Commit: commit}, nil
}

func (r pinnedCallResolver) ResolveImage(repo, path, ref string) (string, error) {
	return "", errString("no image resolution configured")
}

func TestJobDefinitionResolvesMutableRefAndPinsCommit(t *testing.T) {
	t.Parallel()
	files := libraryFiles("#!/bin/sh\necho mutable\n")
	res := pinnedCallResolver{
		files: map[string][]LibraryFile{"refs/heads/main": files},
		ref:   "refs/heads/main",
	}
	wfs, problems := CheckWithResolver(map[string]string{
		".vole/workflows/review.yaml": callerWorkflow("refs/heads/main", ""),
	}, res)
	if len(problems) > 0 {
		t.Fatalf("resolution problems: %v", problems)
	}
	job := wfs[0].Jobs[0]
	if job.JobDefinition == nil {
		t.Fatal("library pin missing")
	}
	if job.JobDefinition.Ref != callCommitA || job.JobDefinition.RequestedRef != "refs/heads/main" {
		t.Fatalf("library pin = %+v, want resolved %s from refs/heads/main", job.JobDefinition, callCommitA)
	}
	if job.ImageRef != callCommitA || job.ImageRequestedRef != "refs/heads/main" ||
		job.ImageRepo != "factory" || job.ImagePath != ".vole/images/agent.yaml" {
		t.Fatalf("library image pin = %+v, want resolved %s from refs/heads/main", job, callCommitA)
	}
}

func TestJobDefinitionRejectsPinnedResolverInvalidCommit(t *testing.T) {
	t.Parallel()
	files := libraryFiles("#!/bin/sh\necho mutable\n")
	for _, commit := range []string{" ", "refs/heads/main", strings.ToUpper(callCommitA), "abcdef01"} {
		res := pinnedCallResolver{
			files:  map[string][]LibraryFile{"refs/heads/main": files},
			ref:    "refs/heads/main",
			commit: commit,
		}
		_, problems := CheckWithResolver(map[string]string{
			".vole/workflows/review.yaml": callerWorkflow("refs/heads/main", ""),
		}, res)
		if len(problems) == 0 || !strings.Contains(strings.Join(problems, "\n"), "invalid resolved commit") {
			t.Fatalf("invalid resolved commit %q: problems = %v", commit, problems)
		}
	}
}

func TestJobDefinitionUseAcceptsRefContainingAtSign(t *testing.T) {
	t.Parallel()
	for _, ref := range []string{"refs/tags/v1@rc", "refs/heads/team/foo@bar", "v1@rc"} {
		got, err := ParseJobDefinitionUse("factory/.vole/jobs/review.yaml@" + ref)
		if err != nil {
			t.Fatalf("ref %q rejected: %v", ref, err)
		}
		if got.Repo != "factory" || got.Path != ".vole/jobs/review.yaml" || got.Ref != ref {
			t.Fatalf("ref %q parsed as %+v", ref, got)
		}
	}
}
