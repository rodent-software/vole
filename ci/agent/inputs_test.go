package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAnInputJobValidatesAndNamesArePreserved(t *testing.T) {
	t.Parallel()
	job := goodJob(t)
	job.ArtifactDecls = []runnerArtifactDecl{
		{Name: "binary", Path: "bin/tool"},
		{Name: "tree", Path: "tree", Release: true},
	}
	job.Inputs = []runnerInput{{
		Artifact: "binary", Path: "tools/tool",
		ProducerRun: job.ID, ProducerAttempt: 1, ProducerJob: "build",
		Digest: strings.Repeat("cd", 32),
		Files: []runnerInputFile{{
			Name: "tool", OID: strings.Repeat("ab", 32), Size: 5, Mode: 0o755,
		}},
	}}
	if err := validateJob(job); err != nil {
		t.Fatalf("a valid input job was refused: %v", err)
	}

	root := t.TempDir()
	writeMode := func(rel, body string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	writeMode("bin/tool", "#!/bin/sh\n", 0o755)
	writeMode("tree/a/file.txt", "a\n", 0o644)
	files, err := collectArtifactDecls(root, job.ArtifactDecls)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("files = %+v", files)
	}
	// The first declaration matched bin/tool; the second walks tree/. Mode and set
	// membership survive the walk.
	if files[0].Set != "tree" || !files[0].Release || files[0].Name != "a/file.txt" ||
		files[1].Set != "binary" || (runtime.GOOS != "windows" && files[1].Mode&0o111 == 0) {
		t.Fatalf("collected = %+v", files)
	}
}

func TestInputJobValidationRefusesBadManifests(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		mutate func(*runnerJob)
		want   string
	}{
		{"artifact decl bad name", func(j *runnerJob) {
			j.ArtifactDecls = []runnerArtifactDecl{{Name: "Bad Name", Path: "dist/tool"}}
		}, "artifact name"},
		{"artifact decl bad path", func(j *runnerJob) {
			j.ArtifactDecls = []runnerArtifactDecl{{Name: "tool", Path: "../tool"}}
		}, "climbs out"},
		{"duplicate artifact names", func(j *runnerJob) {
			j.ArtifactDecls = []runnerArtifactDecl{{Name: "tool", Path: "a"}, {Name: "tool", Path: "b"}}
		}, "repeated"},
		{"input bad artifact", func(j *runnerJob) {
			j.Inputs = []runnerInput{{Artifact: "Bad Name", Path: "x", ProducerRun: j.ID, ProducerAttempt: 1, Digest: strings.Repeat("ab", 32), Files: []runnerInputFile{{Name: "f", OID: strings.Repeat("ab", 32)}}}}
		}, "artifact name"},
		{"input bad path", func(j *runnerJob) {
			j.Inputs = []runnerInput{{Artifact: "tool", Path: "../x", ProducerRun: j.ID, ProducerAttempt: 1, Digest: strings.Repeat("ab", 32), Files: []runnerInputFile{{Name: "f", OID: strings.Repeat("ab", 32)}}}}
		}, "inputs[0].path"},
		{"input bad producer", func(j *runnerJob) {
			j.Inputs = []runnerInput{{Artifact: "tool", Path: "x", ProducerRun: "bad", ProducerAttempt: 1, Digest: strings.Repeat("ab", 32), Files: []runnerInputFile{{Name: "f", OID: strings.Repeat("ab", 32)}}}}
		}, "producer_run"},
		{"input bad digest", func(j *runnerJob) {
			j.Inputs = []runnerInput{{Artifact: "tool", Path: "x", ProducerRun: j.ID, ProducerAttempt: 1, Digest: "bad", Files: []runnerInputFile{{Name: "f", OID: strings.Repeat("ab", 32)}}}}
		}, "digest"},
		{"input no files", func(j *runnerJob) {
			j.Inputs = []runnerInput{{Artifact: "tool", Path: "x", ProducerRun: j.ID, ProducerAttempt: 1, Digest: strings.Repeat("ab", 32)}}
		}, "outside 1.."},
		{"input bad oid", func(j *runnerJob) {
			j.Inputs = []runnerInput{{Artifact: "tool", Path: "x", ProducerRun: j.ID, ProducerAttempt: 1, Digest: strings.Repeat("ab", 32), Files: []runnerInputFile{{Name: "f", OID: "bad"}}}}
		}, "sha256"},
		{"input bad mode", func(j *runnerJob) {
			j.Inputs = []runnerInput{{Artifact: "tool", Path: "x", ProducerRun: j.ID, ProducerAttempt: 1, Digest: strings.Repeat("ab", 32), Files: []runnerInputFile{{Name: "f", OID: strings.Repeat("ab", 32), Mode: 0o1000}}}}
		}, "file mode"},
		{"input error multiline", func(j *runnerJob) { j.InputError = "line\nline" }, "one bounded line"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := goodJob(t)
			job.Trigger = "workflow_run"
			tc.mutate(job)
			err := validateJob(job)
			if err == nil {
				t.Fatal("invalid job was accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestInputDestinationCollisionsAreRefused(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "src", "file"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("src", filepath.Join(work, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, rel := range []string{"src/file", "src", "link/file", "../escape"} {
		if err := checkInputDestination(work, rel); err == nil {
			t.Errorf("destination %q was accepted", rel)
		}
	}
	if err := checkInputDestination(work, "new/path/file"); err != nil {
		t.Errorf("a new destination was refused: %v", err)
	}
}
