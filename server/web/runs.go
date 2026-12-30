package web

// Run logs. A log is an object the runner uploaded and named, one per attempt (see
// runs.Store.RecordAttempt), so it is served from the content-addressed store and never
// assembled or held as text here. A run whose log could not be stored, or one
// recorded by a build from before logs became per-attempt objects, has none. Either
// way it is plain text: a log is not markup and must never be rendered as any.

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/forge/repo"
)

// RunLog serves GET /<name>/runs/<id>/log.
//
// The response is the runner's archived text, streamed from the object store rather
// than read into the page. ?attempt=N opens one attempt and ?step=N opens one step's
// byte range inside that attempt, which is what lets the page show a step log without
// downloading the whole build. ?download=1 sends the same bytes as an attachment.
// http.ServeContent adds Range support, so a huge log can be resumed or partially
// fetched.
func (w *Web) RunLog(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil || w.Logs == nil {
		w.notFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		w.notFound(rw, r)
		return
	}

	// ?attempt=N opens one attempt. The default is the attempt the run is on while
	// it runs, and the newest logged attempt after it has finished.
	logs, err := w.Runs.AttemptLogs(run.ID)
	if err != nil {
		w.Logger("run log %s: attempts: %v", run.ID, err)
	}
	attempt := run.Attempts
	if v := r.URL.Query().Get("attempt"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			w.notFound(rw, r)
			return
		}
		attempt = n
	} else if run.Status != runs.StatusRunning && run.Status != runs.StatusQueued && len(logs) > 0 {
		attempt = logs[len(logs)-1].Attempt
	}

	// ?after=N is the live tail: send the bytes after N and say whether the log is
	// final. A browser polls it while the run is going. N is an absolute offset in
	// the attempt's log, including when ?step=N narrows the response to one step's
	// range: the page starts its counter at that step's start, not at zero.
	after := int64(-1)
	if v := r.URL.Query().Get("after"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			http.Error(rw, "after must be a byte offset", http.StatusBadRequest)
			return
		}
		after = n
	}

	rec, recErr := w.Runs.Attempt(run.ID, attempt)
	if recErr != nil {
		w.Logger("run log %s: attempt: %v", run.ID, recErr)
	}
	final := rec != nil || attempt != run.Attempts ||
		(run.Status != runs.StatusRunning && run.Status != runs.StatusQueued)

	f, info, err := w.Logs.Open(m.Name, run.ID, attempt)
	if err != nil {
		if os.IsNotExist(err) {
			if after >= 0 && final {
				rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
				rw.Header().Set("X-Log-Final", "1")
				return
			}
			w.notFound(rw, r)
			return
		}
		w.Logger("run log %s: open: %v", run.ID, err)
		w.serverError(rw, r, "cannot open the log: "+err.Error())
		return
	}
	defer f.Close()
	size := info.Size()

	stepNumber := 0
	if v := r.URL.Query().Get("step"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			w.notFound(rw, r)
			return
		}
		stepNumber = n
	}
	// ?setup=1 opens the runner's own setup step, which is stored as number 0 and is
	// not one of the workflow's steps. It is a request of its own rather than
	// ?step=0, because zero already means "the whole attempt".
	setupLog := r.URL.Query().Get("setup") == "1"
	if setupLog && stepNumber > 0 {
		w.notFound(rw, r)
		return
	}
	// A step is a byte range in the attempt's log. While the run is live the
	// range comes from the runner's step events rather than the finish record, so
	// the running step can be tailed and a finished step is already stable.
	var stepStart, stepEnd int64
	stepFinal := false
	if stepNumber > 0 || setupLog {
		if rec != nil {
			var step runs.StepResult
			switch {
			case setupLog && rec.Setup == nil:
				w.notFound(rw, r)
				return
			case setupLog:
				step = *rec.Setup
			case stepNumber > len(rec.Steps):
				w.notFound(rw, r)
				return
			default:
				step = rec.Steps[stepNumber-1]
			}
			if step.LogSize <= 0 || step.LogOffset < 0 || step.LogOffset+step.LogSize > size {
				w.notFound(rw, r)
				return
			}
			stepStart, stepEnd = step.LogOffset, step.LogOffset+step.LogSize
			stepFinal = true
		} else {
			live, liveErr := w.Runs.LiveSteps(run.ID, attempt)
			if liveErr != nil {
				w.Logger("run log %s: live steps: %v", run.ID, liveErr)
			}
			found := false
			for _, ev := range live {
				if setupLog {
					if ev.Number != 0 {
						continue
					}
				} else if ev.Number != stepNumber {
					continue
				}
				if ev.LogOffset < 0 || ev.LogOffset > size {
					w.notFound(rw, r)
					return
				}
				stepStart = ev.LogOffset
				if ev.Status == runs.StatusRunning && ev.Finished.IsZero() {
					stepEnd = size
				} else {
					// The step has ended, but the streamer may not have sent its last
					// bytes yet. Keep polling until the file reaches the range the
					// event names rather than stopping at a short read.
					expected := ev.LogOffset + ev.LogSize
					stepEnd = expected
					stepFinal = size >= expected
				}
				if stepEnd > size {
					stepEnd = size
				}
				if stepEnd < stepStart {
					stepEnd = stepStart
				}
				found = true
				break
			}
			if !found {
				w.notFound(rw, r)
				return
			}
		}
	}

	offset, length := int64(0), size
	switch {
	case (stepNumber > 0 || setupLog) && after >= 0:
		if after < stepStart {
			after = stepStart
		}
		if after > stepEnd {
			after = stepEnd
		}
		offset, length = after, stepEnd-after
		rw.Header().Set("Cache-Control", "no-store")
	case after >= 0:
		if after > size {
			after = size
		}
		offset, length = after, size-after
		rw.Header().Set("Cache-Control", "no-store")
	case stepNumber > 0 || setupLog:
		offset, length = stepStart, stepEnd-stepStart
	}
	if stepFinal {
		rw.Header().Set("X-Step-Final", "1")
	}
	if final {
		rw.Header().Set("X-Log-Final", "1")
	}
	if r.URL.Query().Get("download") == "1" {
		rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q",
			releaseSafe(m.Name)+"-"+run.ID+"-attempt-"+strconv.Itoa(attempt)+".log"))
	}
	rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(rw, r, "log", info.ModTime(), io.NewSectionReader(f, offset, length))
}

// runStepView is one row of the run page's step table. A record carries the steps
// that actually ran; the definitions pinned on the run fill in the ones that did not,
// so a failed build still shows the rest of the plan.
type runStepView struct {
	Number   int
	Name     string
	Status   string
	Label    string
	Duration time.Duration
	Started  time.Time
	LogURL   string
	// Setup marks the runner's own work before the workflow's first step. It is
	// stored as step 0 and drawn first, so it never consumes a workflow step number
	// and a reader can see how long the machine took before the job started.
	Setup bool
	// LogOffset is where the step's output starts in the attempt's log. The live
	// viewer starts its byte counter here, because ?after= is an absolute offset
	// even when the response is narrowed to one step's range.
	LogOffset int64
}

// RowID is the DOM id of the step's accordion entry. The live answer patches the
// pieces named after it rather than rebuilding the row, so it has to be stable
// across a run. The setup step is not numbered, so it gets a name of its own.
func (s runStepView) RowID() string {
	if s.Setup {
		return "setup-step"
	}
	return "step-" + strconv.Itoa(s.Number)
}

// setupStepFromRecord is the finished setup step as a row. A failed setup is the
// reason the run is in the error state, so it is the row a reader should land on.
func setupStepFromRecord(run *runs.Run, step runs.StepResult, repo, runID string, attempt int) runStepView {
	status, label := "success", "ok"
	if step.Exit != 0 {
		status, label = "failed", "could not set up"
		if run.Status == runs.StatusCanceled {
			status, label = "canceled", "stopped"
		}
	}
	v := runStepView{Setup: true, Name: runs.SetupStepName, Status: status, Label: label,
		Duration: step.Duration(), Started: step.Started, LogOffset: step.LogOffset}
	if step.LogSize > 0 {
		v.LogURL = fmt.Sprintf("/%s/runs/%s/log?attempt=%d&setup=1", repo, runID, attempt)
	}
	return v
}

// setupStepFromEvent is the same row for a live attempt, before its finish record
// exists. Its log is already tail-able from the event's range.
func setupStepFromEvent(run *runs.Run, ev runs.StepEvent, repo, runID string, attempt int) runStepView {
	v := runStepView{Setup: true, Name: runs.SetupStepName, Status: ev.Status,
		Started: ev.Started, Duration: ev.Duration(), LogOffset: ev.LogOffset}
	switch ev.Status {
	case runs.StatusRunning:
		v.Label = "running"
	case runs.StatusSuccess:
		v.Label = "ok"
	case runs.StatusFailed:
		v.Label = "could not set up"
	case runs.StatusCanceled:
		v.Label = "stopped"
	default:
		v.Label = ev.Status
	}
	if run.Status == runs.StatusCanceled && ev.Status == runs.StatusFailed {
		v.Status, v.Label = "canceled", "stopped"
	}
	v.LogURL = fmt.Sprintf("/%s/runs/%s/log?attempt=%d&setup=1", repo, runID, attempt)
	return v
}

func runSteps(run *runs.Run, rec *runs.Record, live []runs.StepEvent, repo string) []runStepView {
	var out []runStepView
	if rec != nil {
		if rec.Setup != nil {
			out = append(out, setupStepFromRecord(run, *rec.Setup, repo, run.ID, rec.Attempt))
		} else if run.Status == runs.StatusError {
			// A record from before setup was recorded still says the job never reached
			// a step. Keep the row so its reason remains on the page beside the steps
			// rather than only in the attempt's log; the whole attempt is its output.
			out = append(out, runStepView{
				Setup: true, Name: runs.SetupStepName, Status: "failed", Label: "could not set up",
				LogURL: fmt.Sprintf("/%s/runs/%s/log?attempt=%d", repo, run.ID, rec.Attempt),
			})
		}
		for i := range rec.Steps {
			step := rec.Steps[i]
			status, label := "success", "ok"
			if step.Exit != 0 {
				status, label = "failed", fmt.Sprintf("exit %d", step.Exit)
				if run.Status == runs.StatusCanceled {
					// A stop request kills the step that was running. Calling that a failed
					// step would blame the workflow for a decision a maintainer made, so the
					// row says the step was stopped.
					status, label = "canceled", "stopped"
				}
			}
			v := runStepView{
				Number: i + 1, Name: step.Name, Status: status,
				Label: label, Duration: step.Duration(),
				Started: step.Started, LogOffset: step.LogOffset,
			}
			if step.LogSize > 0 {
				v.LogURL = fmt.Sprintf("/%s/runs/%s/log?attempt=%d&step=%d",
					repo, run.ID, rec.Attempt, i+1)
			}
			out = append(out, v)
		}
		for i := len(rec.Steps); i < len(run.Steps); i++ {
			label := "not run"
			if run.Status == runs.StatusRunning {
				label = "pending"
			}
			out = append(out, runStepView{
				Number: i + 1, Name: run.Steps[i].Name, Status: "canceled", Label: label,
			})
		}
		return out
	}

	var setup *runs.StepEvent
	for i := range live {
		if live[i].Number == 0 {
			ev := live[i]
			setup = &ev
			break
		}
	}
	if setup != nil {
		out = append(out, setupStepFromEvent(run, *setup, repo, run.ID, run.Attempts))
	}
	liveByNumber := make(map[int]runs.StepEvent, len(live))
	for _, ev := range live {
		liveByNumber[ev.Number] = ev
	}
	for i := range run.Steps {
		v := runStepView{Number: i + 1, Name: run.Steps[i].Name}
		if ev, ok := liveByNumber[i+1]; ok {
			v.Status = ev.Status
			v.Started = ev.Started
			v.Duration = ev.Duration()
			v.LogOffset = ev.LogOffset
			switch ev.Status {
			case runs.StatusRunning:
				v.Label = "running"
			case runs.StatusSuccess:
				v.Label = "ok"
			case runs.StatusFailed:
				v.Label = fmt.Sprintf("exit %d", ev.Exit)
			case runs.StatusCanceled:
				v.Label = "stopped"
			default:
				v.Label = ev.Status
			}
			v.LogURL = fmt.Sprintf("/%s/runs/%s/log?attempt=%d&step=%d",
				repo, run.ID, run.Attempts, i+1)
			out = append(out, v)
			continue
		}
		status, label := "canceled", "not reported"
		switch run.Status {
		case runs.StatusQueued:
			status, label = "queued", "queued"
		case runs.StatusRunning:
			status, label = "pending", "waiting"
		case runs.StatusCanceled:
			status, label = "canceled", "not run"
		}
		v.Status, v.Label = status, label
		out = append(out, v)
	}
	return out
}

// defaultStepLogURL picks the step a run opens: the running step while it is
// live, the first failure once it is done, otherwise the first workflow step that
// captured output. The setup step is passed over for that last case — its image
// build is not what a successful run page should open on — but it is still the
// fallback when no workflow step wrote anything. A record with no ranges falls back
// to the attempt's full log, which is then the only output there is.
func defaultStepLogURL(steps []runStepView, repo, runID string, attempt int, allowFull bool) string {
	var running, failed, first, fallback string
	for _, step := range steps {
		if step.LogURL == "" {
			continue
		}
		if fallback == "" {
			fallback = step.LogURL
		}
		if running == "" && step.Status == "running" {
			running = step.LogURL
		}
		if failed == "" && step.Status == "failed" {
			failed = step.LogURL
		}
		if first == "" && !step.Setup {
			first = step.LogURL
		}
	}
	switch {
	case running != "":
		return running
	case failed != "":
		return failed
	case first != "":
		return first
	case fallback != "":
		return fallback
	case allowFull && attempt > 0:
		return fmt.Sprintf("/%s/runs/%s/log?attempt=%d", repo, runID, attempt)
	}
	return ""
}

// runLiveVersion is what a queued or running run page polls for. It names every
// part the live fragment can draw: the status and the facts around it, and the
// step rows the logs section holds. The page's clocks tick from the timestamps
// rendered into it, so elapsed time is deliberately absent — a wait for a
// runner, or a step that has not started yet, answers the same version and
// leaves the page where it is. A running step's duration is its clock too; its
// start and its log range are what the row is drawn from.
func runLiveVersion(run *runs.Run, steps []runStepView, logs []runs.LogRef) string {
	h := sha256.New()
	write := func(format string, args ...any) { fmt.Fprintf(h, format, args...) }
	write("%s\n%d\n%t\n%s\n%s\n%s\n%d\n%d\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n%s\n", run.Status, run.Attempts,
		run.CancelRequested, run.CancelActor, run.SupersededBy, run.ConcurrencyGroup, run.Started.UnixNano(),
		run.Finished.UnixNano(), run.Platform, run.Architecture, run.OS, run.Arch, run.Runtime,
		run.LibraryRepo, run.LibraryPath, run.LibraryRef, run.LibraryRequestedRef, run.LibraryWorkflowSHA, run.LibraryWorkflowDigest, run.LibraryDigest)
	for _, b := range run.SecretBindings() {
		write("secret\n%s\n%s\n", b.Name, b.Source)
	}
	for _, step := range steps {
		duration := step.Duration
		if step.Status == runs.StatusRunning {
			duration = 0
		}
		write("%d\n%s\n%s\n%s\n%d\n%d\n%s\n%d\n", step.Number, step.Name,
			step.Status, step.Label, step.Started.UnixNano(), duration,
			step.LogURL, step.LogOffset)
	}
	// The log bar names an attempt, not its size. The size moves while a step
	// streams, and a page that reloaded for every byte count would be the loop
	// this poll exists to avoid.
	for _, log := range logs {
		write("log\n%d\n", log.Attempt)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// hasStepLog reports whether any step recorded a byte range worth showing. The
// run page uses it to decide between the step accordion and the one full log.
func hasStepLog(steps []runStepView) bool {
	for _, step := range steps {
		if step.LogURL != "" {
			return true
		}
	}
	return false
}

// runLogsVersion names what the logs answer draws: the attempt bar, the step
// rows with their statuses and ranges, the runner's setup note and the fallback
// full-log link. It is separate from the head-and-summary version so a stop
// request or an environment report does not touch the reader's steps. Running
// durations are the page's clock and deliberately absent. Which step the page
// opens on is not here either: a live answer patches the rows it already has and
// never moves the open step.
func runLogsVersion(run *runs.Run, steps []runStepView, logs []runs.LogRef,
	logAttempt int, hasLog bool, fullLogURL string) string {
	h := sha256.New()
	write := func(format string, args ...any) { fmt.Fprintf(h, format, args...) }
	write("%d\n%t\n%d\n%s\n%s\n%s\n%s\n", run.Attempts, hasLog, logAttempt,
		run.Status, run.Failure, run.FailureMessage, fullLogURL)
	for _, step := range steps {
		duration := step.Duration
		if step.Status == runs.StatusRunning {
			duration = 0
		}
		write("%d\n%t\n%s\n%s\n%s\n%d\n%d\n%s\n%d\n", step.Number, step.Setup,
			step.Name, step.Status, step.Label, step.Started.UnixNano(), duration,
			step.LogURL, step.LogOffset)
	}
	for _, log := range logs {
		write("log\n%d\n", log.Attempt)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// runView is one run page, and also the fragment a live poll swaps. The head
// and summary are the live region; the logs and artifacts are separate elements
// so a status change does not refetch an open step's output.
type runView struct {
	Page
	Name          string
	Run           *runs.Run
	Steps         []runStepView
	DefaultLogURL string
	FullLogURL    string
	Duration      time.Duration
	Wait          time.Duration
	Artifacts     []runs.Artifact
	Inputs        []runs.InputPin
	Coverage      *runs.CoverageSummary
	Logs          []runs.LogRef
	HasLog        bool
	Live          bool
	// Refresh keeps a queued or running page polling. A finished run has
	// nothing left to learn, and its last live answer stops the poll.
	Refresh bool
	// LiveURL is the poll. LiveVersion covers the head and summary; LogsVersion
	// covers the step rows and log bar, so the poll leaves the logs alone when
	// only a status or the environment moved.
	LiveURL     string
	LiveVersion string
	LogsVersion string
	LogAttempt  int
	Attestation *runs.Attestation
	Signer      string
	CountsWhy   string
	CanCancel   bool
	CanRerun    bool
	// SwapLogs is set on a live answer whose client has an older logs version.
	// The answer patches the step rows the page already has rather than
	// replacing them, so an open step keeps its output and the reader's place.
	SwapLogs bool
	// ReplaceLogs is set instead when a patch cannot apply: the client's rows
	// came from an older attempt, whose log and step ranges are not this one's.
	ReplaceLogs bool
}

// runViewFor reads everything the run page and its live fragment draw. Both
// callers ask the same questions, so they cannot disagree about what a run says.
func (w *Web) runViewFor(r *http.Request, m *repo.Meta, run *runs.Run) runView {
	view := runView{
		Page: w.page(r, m.Name+" · run "+run.JobTitle()),
		Name: m.Name, Run: run, Wait: run.Wait(),
	}
	arts, err := w.Runs.Artifacts(run.ID)
	if err != nil {
		w.Logger("run page %s: artifacts: %v", run.ID, err)
	}
	view.Artifacts = arts
	pins, err := w.Runs.PinnedInputs(run.ID)
	if err != nil {
		w.Logger("run page %s: inputs: %v", run.ID, err)
	}
	view.Inputs = pins
	cov, err := w.Runs.Coverage(run.ID)
	if err != nil {
		w.Logger("run page %s: coverage: %v", run.ID, err)
	}
	view.Coverage = cov
	// One log per attempt: a job that killed two runners has three, and the one
	// somebody wants is usually the attempt that died.
	logs, err := w.Runs.AttemptLogs(run.ID)
	if err != nil {
		w.Logger("run page %s: logs: %v", run.ID, err)
	}
	view.Logs = logs
	// Who signed this result. The attestation names the party that did the work, not
	// the instance: a result the server wrote could only restate the row.
	att, err := w.Runs.Attestation(run.ID)
	if err != nil {
		w.Logger("run page %s: attestation: %v", run.ID, err)
	}
	view.Attestation = att
	if att != nil {
		view.Signer = w.who(att.Signer)
	}
	// The attempt is where the step timings and per-step log ranges live. It is
	// stored with the result, so the page needs no tree walk.
	rec, live := w.liveRunState(run)
	// Whether this result counts as a check, by the same rule the gate applies.
	// Only a green run that does not gate a branch needs an explanation: the page
	// is where somebody asks that, so the answer belongs here rather than only in
	// a refusal at push time.
	ac, aclErr := m.ACL()
	if aclErr != nil {
		w.Logger("run page %s: acl: %v", run.ID, aclErr)
	}
	if run.Status == runs.StatusSuccess {
		switch {
		case att == nil:
			// A finished run always has a record — the gate refuses a finish without one — so
			// this is a row that lost its evidence, not a weak result.
			view.CountsWhy = "no record of who reported it"
		case ac != nil && !ac.CanReport(att.Signer):
			view.CountsWhy = view.Signer + " is not a runner for this repository"
		}
	}
	canManage := false
	if pr := w.principal(r); pr != nil && ac != nil {
		canManage = ac.CanTriage(pr.account.Name)
	}
	// Total time is from the first lease to the runner's own finish when a record
	// exists, rather than to the moment the server closed the lease after the push.
	end := run.Finished
	if rec != nil && !rec.Finished.IsZero() {
		end = rec.Finished
	}
	if end.IsZero() && !run.Started.IsZero() {
		end = time.Now().UTC()
	}
	if !run.Started.IsZero() && !end.IsZero() && end.After(run.Started) {
		view.Duration = end.Sub(run.Started)
	}
	view.LogAttempt = run.Attempts
	if len(logs) > 0 && run.Status != runs.StatusRunning {
		view.LogAttempt = logs[len(logs)-1].Attempt
	}
	view.Steps = runSteps(run, rec, live, m.Name)
	view.Refresh = run.Status == runs.StatusRunning || run.Status == runs.StatusQueued
	view.Live = run.Status == runs.StatusRunning
	view.HasLog = len(logs) > 0 || run.Status == runs.StatusRunning
	view.DefaultLogURL = defaultStepLogURL(view.Steps, m.Name, run.ID, view.LogAttempt,
		run.Status != runs.StatusRunning)
	// A record written before runs captured per-step byte ranges has no step
	// logs. Fall back to the attempt's full log, so those runs are still readable
	// rather than showing a stack of empty steps. Without an archived log there is
	// nothing to fall back to, and the link would only answer 404.
	if view.HasLog && run.Status != runs.StatusRunning && view.LogAttempt > 0 &&
		!hasStepLog(view.Steps) {
		view.FullLogURL = fmt.Sprintf("/%s/runs/%s/log?attempt=%d", m.Name, run.ID, view.LogAttempt)
	}
	view.LiveURL = fmt.Sprintf("/%s/runs/%s/live", m.Name, run.ID)
	view.LiveVersion = runLiveVersion(run, view.Steps, view.Logs)
	view.LogsVersion = runLogsVersion(run, view.Steps, view.Logs, view.LogAttempt,
		view.HasLog, view.FullLogURL)
	view.CanCancel = canManage && (run.Status == runs.StatusQueued ||
		(run.Status == runs.StatusRunning && !run.CancelRequested))
	view.CanRerun = canManage && run.Status != runs.StatusQueued && run.Status != runs.StatusRunning
	return view
}

// RunPage shows one run: what it ran, how it ended, its log and the files it
// published. The run page is the home an artifact needs — a download with no
// description of the build that produced it is a file with no provenance.
func (w *Web) RunPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil {
		w.notFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		w.notFound(rw, r)
		return
	}
	w.render(rw, "run", w.runViewFor(r, m, run), 0)
}

// RunLive answers the poll behind a queued or running run page. Without the htmx
// header it is the version of the live state the page was drawn from, which is
// what the integration test and a script ask for. With the header it is the
// head-and-summary fragment itself, plus the logs and artifacts out of band when
// their own versions moved. The logs answer patches the step rows the page has
// rather than replacing them, unless the page's rows belong to another attempt.
// A request that already has the current versions is answered 204, so an
// unchanged page swaps nothing.
func (w *Web) RunLive(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil {
		w.notFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		w.notFound(rw, r)
		return
	}
	view := w.runViewFor(r, m, run)
	rw.Header().Set("Vary", "HX-Request")
	if r.Header.Get("HX-Request") == "" {
		rw.Header().Set("Cache-Control", "no-store")
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		rw.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(rw, view.LiveVersion)
		return
	}
	rw.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("version") == view.LiveVersion &&
		r.URL.Query().Get("logs") == view.LogsVersion {
		rw.WriteHeader(http.StatusNoContent)
		return
	}
	view.SwapLogs = r.URL.Query().Get("logs") != view.LogsVersion
	// A patch names elements the client already has. A client whose rows were
	// drawn from another attempt has neither those rows nor that log, so it gets
	// the section itself, exactly as a fresh page would. A page too old to send
	// its attempt counts as one of those.
	view.ReplaceLogs = view.SwapLogs &&
		r.URL.Query().Get("attempt") != strconv.Itoa(view.LogAttempt)
	w.render(rw, "run_live", view, 0)
}

// liveRunState loads the two views of an attempt that can exist while a run is
// live: the finish record, or the runner's step events. A requeued run is on a
// newer attempt, so the previous attempt's record is history, reachable through
// its log link rather than the current step list.
func (w *Web) liveRunState(run *runs.Run) (*runs.Record, []runs.StepEvent) {
	rec, err := w.Runs.NewestAttempt(run.ID)
	if err != nil {
		w.Logger("run page %s: record: %v", run.ID, err)
	}
	if rec != nil && rec.Attempt != run.Attempts {
		rec = nil
	}
	var live []runs.StepEvent
	if run.Status == runs.StatusRunning {
		if list, err := w.Runs.LiveSteps(run.ID, run.Attempts); err != nil {
			w.Logger("run page %s: live steps: %v", run.ID, err)
		} else {
			live = list
		}
	}
	return rec, live
}

// RunArtifact serves one of a run's published files. The bytes are already in the
// store, so nothing is copied to serve them; the object id is the validator and the
// disposition is always an attachment.
func (w *Web) RunArtifact(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil || w.LFS == nil {
		w.notFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		w.notFound(rw, r)
		return
	}
	arts, err := w.Runs.Artifacts(run.ID)
	if err != nil {
		w.serverError(rw, r, "cannot read this run: "+err.Error())
		return
	}
	name := r.PathValue("path")
	var art *runs.Artifact
	for i := range arts {
		if arts[i].Name == name {
			art = &arts[i]
			break
		}
	}
	if art == nil {
		w.notFound(rw, r)
		return
	}
	f, _, err := w.LFS.Open(m.Name, art.OID)
	if err != nil {
		w.Logger("run artifact %s/%s: %v", run.ID, name, err)
		w.notFound(rw, r)
		return
	}
	defer f.Close()

	rw.Header().Set("ETag", `"`+art.OID+`"`)
	rw.Header().Set("Content-Type", artifactType(name))
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", releaseSafe(path.Base(name))))
	rw.Header().Set("Cache-Control", w.downloadCacheControl(m))
	http.ServeContent(rw, r, releaseSafe(path.Base(name)), time.Time{}, f)
}

// RunCoverage serves the raw coverage report a run published. Like artifacts the
// bytes live in the object store, so the download is the stored file; the run page
// shows the parsed summary beside it.
func (w *Web) RunCoverage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil || w.LFS == nil {
		w.notFound(rw, r)
		return
	}
	run, err := w.Runs.Get(r.PathValue("id"))
	if err != nil || run == nil || run.Repo != m.Name {
		w.notFound(rw, r)
		return
	}
	cov, err := w.Runs.Coverage(run.ID)
	if err != nil {
		w.serverError(rw, r, "cannot read this run: "+err.Error())
		return
	}
	if cov == nil || cov.OID == "" {
		w.notFound(rw, r)
		return
	}
	f, _, err := w.LFS.Open(m.Name, cov.OID)
	if err != nil {
		w.Logger("run coverage %s: %v", run.ID, err)
		w.notFound(rw, r)
		return
	}
	defer f.Close()
	name := path.Base(cov.Path)
	rw.Header().Set("ETag", `"`+cov.OID+`"`)
	rw.Header().Set("Content-Type", artifactType(cov.Path))
	rw.Header().Set("X-Content-Type-Options", "nosniff")
	rw.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", releaseSafe(name)))
	rw.Header().Set("Cache-Control", w.downloadCacheControl(m))
	http.ServeContent(rw, r, releaseSafe(name), time.Time{}, f)
}

// runsListView is the runs tab and the fragment its poll swaps back in. The
// counts, the rows, and the pager move together: a run that starts or finishes
// changes all three, and leaving one behind is a page that disagrees with
// itself. LiveURL is where the poll asks for the next copy.
//
// The count of runs that could not run is ErrorCount, not Error: Page carries the
// string the chrome renders as a flash, and a field of another type under the same
// name shadows it. A non-zero count then reads as a message, so the page drew the
// number in a red banner and could never show a real one.
type runsListView struct {
	Page
	Name       string
	Runs       []*runs.Run
	State      string
	Success    int
	Failed     int
	ErrorCount int
	Running    int
	Queued     int
	Canceled   int
	Total      int
	Pager      pager
	LiveURL    string
}

// runsList reads the queue once for the page and for the poll that refreshes it.
func (w *Web) runsList(m *repo.Meta, r *http.Request) (runsListView, error) {
	counts, err := w.Runs.StatusCounts(m.Name)
	if err != nil {
		return runsListView{}, err
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	state := r.URL.Query().Get("state")
	filtered := total
	if state != "" {
		filtered = counts[state]
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pg := newPager(filtered, listPageSize, page, func(n int) string {
		return runListURL(m.Name, state, n)
	})
	pg.Label = "Run pages"
	from, to := pg.rows()
	shown, err := w.Runs.RecentPage(m.Name, state, to-from, from)
	if err != nil {
		return runsListView{}, err
	}
	return runsListView{
		Page: w.page(r, m.Name+" · runs"), Name: m.Name, Runs: shown, State: state,
		Success: counts[runs.StatusSuccess], Failed: counts[runs.StatusFailed],
		ErrorCount: counts[runs.StatusError],
		Running:    counts[runs.StatusRunning], Queued: counts[runs.StatusQueued],
		Canceled: counts[runs.StatusCanceled], Total: total, Pager: pg,
		LiveURL: runLiveURL(m.Name, state, page),
	}, nil
}

// RunsPage lists a repository's jobs, newest first and paged. It is the history a
// run page cannot give you: the queue row is the only place a build that never
// produced a record is visible, so the list includes queued and running work too.
func (w *Web) RunsPage(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil {
		w.notFound(rw, r)
		return
	}
	view, err := w.runsList(m, r)
	if err != nil {
		w.Logger("runs page %s: %v", m.Name, err)
		w.serverError(rw, r, "cannot read the queue: "+err.Error())
		return
	}
	w.render(rw, "runs", view, 0)
}

// RunsLive answers the runs tab's poll with the counts, rows, and pager alone.
// The page swaps that fragment into the element it already has, so the heading,
// the reader's place, and the stale note stay where they are.
func (w *Web) RunsLive(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil {
		w.notFound(rw, r)
		return
	}
	view, err := w.runsList(m, r)
	if err != nil {
		w.Logger("runs live %s: %v", m.Name, err)
		w.serverError(rw, r, "cannot read the queue: "+err.Error())
		return
	}
	w.render(rw, "runs_list", view, 0)
}

// runLiveURL is the poll's URL for the same slice of the list the reader is on.
// It keeps the status filter and the page without becoming a second set of
// paging links: the pager still navigates to /runs.
func runLiveURL(name, state string, page int) string {
	u := "/" + name + "/runs/live"
	v := url.Values{}
	if state != "" {
		v.Set("state", state)
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	if q := v.Encode(); q != "" {
		return u + "?" + q
	}
	return u
}

// runListURL keeps the status filter on every page link, so paging never widens
// the list back to every status.
func runListURL(name, state string, page int) string {
	v := url.Values{}
	if state != "" {
		v.Set("state", state)
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	if q := v.Encode(); q != "" {
		return "/" + name + "/runs?" + q
	}
	return "/" + name + "/runs"
}

// runStatusLabel is the stored status as a reader should see it. The value stays the
// key the gate and the list filters use; "error" is the one that needs words, because
// a run that never started is not a run that failed.
func runStatusLabel(status string) string {
	if status == runs.StatusError {
		return "could not run"
	}
	return status
}
