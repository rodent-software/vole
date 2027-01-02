package agent

import (
	"strings"
	"testing"

	"rodent.software/vole/ci"
)

func libraryJob(t *testing.T) *runnerJob {
	t.Helper()
	job := goodJob(t)
	definition := []byte("version: 1\njob:\n  image-file: verify\n  guest: linux-amd64\n  steps:\n    - run: true\n")
	files := []ci.LibraryFile{
		{Path: ".vole/jobs/reviewer.yaml", Content: definition, Mode: ci.LibraryFileMode},
		{Path: ".vole/agents/review.sh", Content: []byte("#!/bin/sh\n"), Mode: ci.LibraryFileExec},
	}
	digest, err := ci.ValidateLibraryFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	job.LibraryRepo = "factory"
	job.LibraryPath = ".vole/jobs/reviewer.yaml"
	job.LibraryRef = strings.Repeat("a", 40)
	job.LibraryWorkflowSHA = ci.GitBlobSHA(definition)
	job.LibraryWorkflowDigest = ci.ContentDigest(definition)
	job.LibraryDigest = digest
	job.LibraryFiles = files
	return job
}

func TestValidLibraryJobPasses(t *testing.T) {
	t.Parallel()
	if err := validateJob(libraryJob(t)); err != nil {
		t.Fatalf("valid library job refused: %v", err)
	}
}

func TestLeasedLibraryIsRevalidated(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*runnerJob)
		want   string
	}{
		{"bad source", func(j *runnerJob) { j.LibraryRef = "main" }, "job definition source"},
		{"bad definition blob", func(j *runnerJob) { j.LibraryWorkflowSHA = "nope" }, "blob id"},
		{"bad definition digest", func(j *runnerJob) { j.LibraryWorkflowDigest = "nope" }, "sha256"},
		{"bad files digest", func(j *runnerJob) { j.LibraryDigest = strings.Repeat("0", 64) }, "does not match"},
		{"traversal path", func(j *runnerJob) {
			j.LibraryFiles[0].Path = ".vole/../escape"
			j.LibraryDigest = ci.LibraryDigest(j.LibraryFiles)
		}, "library files"},
		{"missing definition file", func(j *runnerJob) {
			j.LibraryFiles = j.LibraryFiles[1:]
			d, _ := ci.ValidateLibraryFiles(j.LibraryFiles)
			j.LibraryDigest = d
		}, "missing from the pinned files"},
		{"tampered definition bytes", func(j *runnerJob) {
			j.LibraryFiles[0].Content = []byte("tampered")
			j.LibraryDigest = ci.LibraryDigest(j.LibraryFiles)
		}, "job definition digest"},
		{"reserved library root", func(j *runnerJob) {
			j.Env = map[string]string{"VOLE_LIBRARY_ROOT": "/tmp/fake"}
		}, "set by the runner"},
		{"reserved library commit", func(j *runnerJob) {
			j.Env = map[string]string{"VOLE_LIBRARY_COMMIT": strings.Repeat("b", 40)}
		}, "set by the runner"},
		{"bad secret source", func(j *runnerJob) {
			j.Secrets = map[string]runnerSecret{"KEY": {Version: 1, Value: "v", Source: "lower"}}
		}, "source"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := libraryJob(t)
			tc.mutate(job)
			err := validateJob(job)
			if err == nil {
				t.Fatal("invalid library job accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

// A job queued before the rename still carries the legacy .vole/workflows
// library path. A runner upgraded before the job finishes must accept and pin it
// the same way as a current .vole/jobs definition.
func TestLegacyWorkflowLibraryPathStillValidatesForInFlightJob(t *testing.T) {
	t.Parallel()
	job := libraryJob(t)
	job.LibraryPath = ".vole/workflows/reviewer.yml"
	job.LibraryFiles[0].Path = job.LibraryPath
	digest, err := ci.ValidateLibraryFiles(job.LibraryFiles)
	if err != nil {
		t.Fatal(err)
	}
	job.LibraryDigest = digest
	if err := validateJob(job); err != nil {
		t.Fatalf("legacy in-flight library job refused: %v", err)
	}

	// A path outside the flat legacy workflow directory is still rejected.
	bad := libraryJob(t)
	bad.LibraryPath = ".vole/workflows/sub/reviewer.yaml"
	if err := validateJob(bad); err == nil || !strings.Contains(err.Error(), "job definition source") {
		t.Fatalf("nested legacy path error = %v", err)
	}
}
