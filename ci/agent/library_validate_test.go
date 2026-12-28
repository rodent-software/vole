package agent

import (
	"strings"
	"testing"

	"rodent.software/vole/ci"
)

func libraryJob(t *testing.T) *runnerJob {
	t.Helper()
	job := goodJob(t)
	workflow := []byte("version: 1\non:\n  workflow-call:\njobs:\n  review:\n    image-file: verify\n    guest: linux-amd64\n    steps:\n      - run: true\n")
	files := []ci.LibraryFile{
		{Path: ".vole/workflows/reviewer.yaml", Content: workflow, Mode: ci.LibraryFileMode},
		{Path: ".vole/agents/review.sh", Content: []byte("#!/bin/sh\n"), Mode: ci.LibraryFileExec},
	}
	digest, err := ci.ValidateLibraryFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	job.LibraryRepo = "factory"
	job.LibraryPath = ".vole/workflows/reviewer.yaml"
	job.LibraryRef = strings.Repeat("a", 40)
	job.LibraryWorkflowSHA = ci.GitBlobSHA(workflow)
	job.LibraryWorkflowDigest = ci.ContentDigest(workflow)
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
		{"bad source", func(j *runnerJob) { j.LibraryRef = "main" }, "library source"},
		{"bad workflow blob", func(j *runnerJob) { j.LibraryWorkflowSHA = "nope" }, "blob id"},
		{"bad workflow digest", func(j *runnerJob) { j.LibraryWorkflowDigest = "nope" }, "sha256"},
		{"bad files digest", func(j *runnerJob) { j.LibraryDigest = strings.Repeat("0", 64) }, "does not match"},
		{"traversal path", func(j *runnerJob) {
			j.LibraryFiles[0].Path = ".vole/../escape"
			j.LibraryDigest = ci.LibraryDigest(j.LibraryFiles)
		}, "library files"},
		{"missing workflow file", func(j *runnerJob) {
			j.LibraryFiles = j.LibraryFiles[1:]
			d, _ := ci.ValidateLibraryFiles(j.LibraryFiles)
			j.LibraryDigest = d
		}, "missing from the pinned files"},
		{"tampered workflow bytes", func(j *runnerJob) {
			j.LibraryFiles[0].Content = []byte("tampered")
			j.LibraryDigest = ci.LibraryDigest(j.LibraryFiles)
		}, "workflow digest"},
		{"reserved library root", func(j *runnerJob) {
			j.Env = map[string]string{"VOLE_LIBRARY_ROOT": "/tmp/fake"}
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
