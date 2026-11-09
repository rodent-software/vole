package landing

// The gate reads one job's newest run for a commit and turns it into a gap or
// nothing. Before #246 every non-success was a refusal, so a runner that could not
// start the job red-flagged a commit whose tests passed. These cases pin which
// statuses are the author's problem and which are the machine's.

import (
	"strings"
	"testing"

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
)

func TestCheckGapReadsEveryRunStatus(t *testing.T) {
	t.Parallel()
	wf := &ci.Workflow{Path: ".vole/workflows/verify.yaml", Branches: []string{"*"}}
	job := ci.Job{ID: "verify"}
	const sha = "0123456789abcdef0123456789abcdef01234567"

	cases := []struct {
		name    string
		run     *runs.Run
		gap     bool
		wait    bool
		wantHas []string
	}{
		{
			name: "no run is a wait", gap: true, wait: true,
			wantHas: []string{"no run", "push the branch"},
		},
		{
			name: "a failed job is a refusal", wait: false, gap: true,
			run:     &runs.Run{Status: runs.StatusFailed, ExitCode: 1},
			wantHas: []string{"failed", "exit 1"},
		},
		{
			name: "a canceled job is a refusal", wait: false, gap: true,
			run:     &runs.Run{Status: runs.StatusCanceled},
			wantHas: []string{"canceled"},
		},
		{
			// The case this rule exists for: the runner could not build the image, so
			// nothing ran and the commit is not what stopped it.
			name: "a job that never started is a wait", wait: true, gap: true,
			run: &runs.Run{
				ID: "01M6YY97B5V966TVRED4QA2643", Status: runs.StatusError,
				Failure:        runs.FailureSetup,
				FailureMessage: `building image-file "verify" exited 125`,
			},
			wantHas: []string{
				"could not run",
				`building image-file "verify" exited 125`,
				"vole run rerun 01M6YY97B5V966TVRED4QA2643",
			},
		},
		{
			name: "a queued job is a wait", gap: true, wait: true,
			run:     &runs.Run{Status: runs.StatusQueued},
			wantHas: []string{"queued", "wait"},
		},
		{
			name: "a passing job is no gap",
			run:  &runs.Run{Status: runs.StatusSuccess},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			problem, wait, gap := checkGap(wf, job, sha, c.run)
			if gap != c.gap || wait != c.wait {
				t.Fatalf("checkGap = gap %v wait %v, want gap %v wait %v (%q)",
					gap, wait, c.gap, c.wait, problem)
			}
			for _, want := range c.wantHas {
				if !strings.Contains(problem, want) {
					t.Fatalf("the gap does not say %q: %q", want, problem)
				}
			}
		})
	}
}

// A run with no recorded reason still says something a reader can act on, rather than
// trailing off after the status.
func TestCheckGapNamesAMissingReason(t *testing.T) {
	t.Parallel()
	wf := &ci.Workflow{Path: "verify.yaml"}
	run := &runs.Run{ID: "run1", Status: runs.StatusError, Failure: runs.FailureSetup}
	problem, wait, gap := checkGap(wf, ci.Job{ID: "verify"}, "0123456", run)
	if !gap || !wait {
		t.Fatalf("checkGap = gap %v wait %v", gap, wait)
	}
	if !strings.Contains(problem, "the runner recorded no reason") {
		t.Fatalf("the gap does not account for a missing reason: %q", problem)
	}
}
