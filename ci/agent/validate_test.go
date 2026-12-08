package agent

// A leased job is a payload from the network. These are the fields the runner
// would otherwise turn into a path, a container argument or a shell script, so
// each one is pinned as refused when it is the wrong shape.

import (
	"strings"
	"testing"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/core/id"
)

func goodJob(t *testing.T) *runnerJob {
	t.Helper()
	runID, err := id.New(time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return &runnerJob{
		ID:          runID,
		Repo:        "demo",
		SHA:         "0123456789abcdef0123456789abcdef01234567",
		Ref:         "refs/heads/main",
		Branch:      "main",
		Workflow:    "ci",
		Job:         "test",
		WorkflowSHA: "0123456789abcdef0123456789abcdef01234567",
		StepsSHA:    strings.Repeat("ab", 32),
		Attempt:     1,
		Image:       "paca://forge.example.com/base-images/images/alpine:3.22",
		Steps:       []runnerStep{{Name: "build", Run: "make", Timeout: "10m"}},
	}
}

func TestAValidJobPasses(t *testing.T) {
	t.Parallel()
	if err := validateJob(goodJob(t)); err != nil {
		t.Fatalf("a valid job was refused: %v", err)
	}
}

func TestJobFieldsAreRevalidated(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*runnerJob)
		field  string
	}{
		{"repository climbs out", func(j *runnerJob) { j.Repo = "../../etc" }, "repository"},
		{"repository has a slash", func(j *runnerJob) { j.Repo = "a/b" }, "repository"},
		{"sha is not a commit", func(j *runnerJob) { j.SHA = "HEAD" }, "commit"},
		{"sha is uppercase", func(j *runnerJob) { j.SHA = strings.ToUpper(j.SHA) }, "commit"},
		{"ref is a path", func(j *runnerJob) { j.Ref = "refs/heads/../../etc/passwd" }, "ref"},
		{"ref is not a namespace", func(j *runnerJob) { j.Ref = "main" }, "ref"},
		{"branch has a colon", func(j *runnerJob) { j.Branch = "main:x" }, "branch"},
		{"tag has a newline", func(j *runnerJob) { j.Tag = "v1\nv2" }, "tag"},
		{"pages climbs out", func(j *runnerJob) { j.Pages = &runnerPages{Path: "../../etc"} }, "pages"},
		{"pages is a glob", func(j *runnerJob) { j.Pages = &runnerPages{Path: "dist/*"} }, "pages"},
		{"artifact climbs out", func(j *runnerJob) { j.Artifacts = []string{"../secret"} }, "artifacts"},
		{"artifact is absolute", func(j *runnerJob) { j.Artifacts = []string{"/etc/passwd"} }, "artifacts"},
		{"release artifact climbs out", func(j *runnerJob) { j.ReleaseArtifacts = []string{"../../x"} }, "release_artifacts"},
		{"image file climbs out", func(j *runnerJob) { j.Image = "file:../x"; j.ImageFile = "../x"; j.ImageSHA = strings.Repeat("ab", 32) }, "image"},
		{"image file has no digest", func(j *runnerJob) { j.Image = "file:go"; j.ImageFile = "go" }, "digest"},
		{"image is a flag", func(j *runnerJob) { j.Image = "--privileged" }, "image"},
		{"run id is not a run id", func(j *runnerJob) { j.ID = "run-1" }, "run id"},
		{"attempt is zero", func(j *runnerJob) { j.Attempt = 0 }, "attempt"},
		{"step has no script", func(j *runnerJob) { j.Steps = []runnerStep{{Name: "x"}} }, "script"},
		{"step times out for a week", func(j *runnerJob) {
			j.Steps = []runnerStep{{Name: "x", Run: "true", Timeout: "168h"}}
		}, "timeout"},
		{"job budget is not a duration", func(j *runnerJob) { j.Timeout = "2 hours" }, "timeout"},
		{"job budget is negative", func(j *runnerJob) { j.Timeout = "-5m" }, "timeout"},
		{"job budget is a week", func(j *runnerJob) { j.Timeout = "168h" }, "timeout"},
		{"env value is two lines", func(j *runnerJob) { j.Env = map[string]string{"A": "1\n2"} }, "env.A"},
		{"env name is not a name", func(j *runnerJob) { j.Env = map[string]string{"A B": "1"} }, "variable name"},
		{"workflow name is empty", func(j *runnerJob) { j.Workflow = "" }, "workflow"},
	}
	for _, c := range cases {
		job := goodJob(t)
		c.mutate(job)
		err := validateJob(job)
		if err == nil {
			t.Fatalf("%s: accepted", c.name)
		}
		if !strings.Contains(err.Error(), c.field) {
			t.Fatalf("%s: error does not mention %q: %v", c.name, c.field, err)
		}
	}
}

func TestJobWithTooManyStepsIsRefused(t *testing.T) {
	t.Parallel()
	job := goodJob(t)
	job.Steps = make([]runnerStep, ci.MaxSteps+1)
	for i := range job.Steps {
		job.Steps[i] = runnerStep{Name: "s", Run: "true"}
	}
	if err := validateJob(job); err == nil {
		t.Fatal("a job with too many steps was accepted")
	}
}

func TestLeasedSecretsAreRevalidated(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*runnerJob)
		want   string
	}{
		{"not a name", func(j *runnerJob) {
			j.Secrets = map[string]runnerSecret{"lower": {Version: 1, Value: "x"}}
		}, "not a secret name"},
		{"would replace a runner variable", func(j *runnerJob) {
			j.Secrets = map[string]runnerSecret{"HOME": {Version: 1, Value: "/tmp"}}
		}, "variable the runner sets"},
		{"no version", func(j *runnerJob) {
			j.Secrets = map[string]runnerSecret{"KEY": {Value: "x"}}
		}, "no version"},
		{"nul byte", func(j *runnerJob) {
			j.Secrets = map[string]runnerSecret{"KEY": {Version: 1, Value: "a\x00b"}}
		}, "NUL"},
		{"larger than one variable", func(j *runnerJob) {
			j.Secrets = map[string]runnerSecret{"KEY": {Version: 1, Value: strings.Repeat("x", ci.MaxSecretBytes)}}
		}, "larger than one environment variable"},
		{"missing name is not a name", func(j *runnerJob) {
			j.Missing = []runnerSecretIssue{{Name: "not a name"}}
		}, "the runner can report"},
		{"missing reason is two lines", func(j *runnerJob) {
			j.Missing = []runnerSecretIssue{{Name: "KEY", Reason: "one\ntwo"}}
		}, "the runner can report"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			job := goodJob(t)
			c.mutate(job)
			err := validateJob(job)
			if err == nil {
				t.Fatal("the job was accepted")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v; want one mentioning %q", err, c.want)
			}
		})
	}

	// A delivered value and a missing name are both normal.
	job := goodJob(t)
	job.Secrets = map[string]runnerSecret{"DEPLOY_KEY": {Version: 2, Value: "s3cret"}}
	job.Missing = []runnerSecretIssue{{Name: "NOT_SET"}}
	if err := validateJob(job); err != nil {
		t.Fatalf("a valid job with secrets was refused: %v", err)
	}
}

// Services arrive in the lease, so the runner checks the names, images, and
// environment it is about to turn into container arguments.
func TestServicesAreRevalidated(t *testing.T) {
	t.Parallel()
	valid := func() *runnerJob {
		j := goodJob(t)
		j.Network = ci.NetworkBridge
		j.Services = []runnerService{{
			ID:    "db",
			Image: "paca://forge.example.com/base-images/images/postgres:17",
			Env:   map[string]string{"POSTGRES_PASSWORD": "test"},
		}}
		return j
	}
	if err := validateJob(valid()); err != nil {
		t.Fatalf("a valid service job was refused: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*runnerJob)
		want   string
	}{
		{"no bridge", func(j *runnerJob) { j.Network = "" }, "network: bridge"},
		{"none", func(j *runnerJob) { j.Network = ci.NetworkNone }, "network: bridge"},
		{"bad name", func(j *runnerJob) { j.Services[0].ID = "DB" }, "service name"},
		{"duplicate name", func(j *runnerJob) {
			j.Services = append(j.Services, j.Services[0])
		}, "listed twice"},
		{"no image", func(j *runnerJob) { j.Services[0].Image = "" }, "image"},
		{"image file", func(j *runnerJob) { j.Services[0].Image = "file:db" }, "reserved for image-file"},
		{"bad env", func(j *runnerJob) { j.Services[0].Env = map[string]string{"A B": "1"} }, "variable name"},
		{"multiline env", func(j *runnerJob) { j.Services[0].Env = map[string]string{"A": "1\n2"} }, "one line"},
	}
	for _, c := range cases {
		job := valid()
		c.mutate(job)
		err := validateJob(job)
		if err == nil {
			t.Fatalf("%s: accepted", c.name)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: error does not mention %q: %v", c.name, c.want, err)
		}
	}
}

func TestTooManyServicesAreRefused(t *testing.T) {
	t.Parallel()
	j := goodJob(t)
	j.Network = ci.NetworkBridge
	for i := 0; i <= ci.MaxServices; i++ {
		j.Services = append(j.Services, runnerService{ID: "s" + string(rune('a'+i)), Image: "paca://forge.example.com/base-images/images/alpine:3.22"})
	}
	if err := validateJob(j); err == nil || !strings.Contains(err.Error(), "services, limit") {
		t.Fatalf("too many services: %v", err)
	}
}
