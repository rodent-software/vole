package web

// Run logs. A log is an object the runner uploaded and named, one per attempt (see
// runs.Store.RecordAttempt), so it is served from the content-addressed store and never
// assembled or held as text here. A run whose log could not be stored, or one
// recorded by a build from before logs became per-attempt objects, has none. Either
// way it is plain text: a log is not markup and must never be rendered as any.

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"time"

	"rodent.software/vole/ci/runs"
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
	// final. A browser polls it while the run is going.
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
	// A step is a byte range in the attempt's log. While the run is live the
	// range comes from the runner's step events rather than the finish record, so
	// the running step can be tailed and a finished step is already stable.
	var stepStart, stepEnd int64
	stepFinal := false
	if stepNumber > 0 {
		if rec != nil {
			if stepNumber > len(rec.Steps) {
				w.notFound(rw, r)
				return
			}
			step := rec.Steps[stepNumber-1]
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
				if ev.Number != stepNumber {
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
	case stepNumber > 0 && after >= 0:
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
	case stepNumber > 0:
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
	Number    int
	Name      string
	Status    string
	Label     string
	Duration  time.Duration
	Started   time.Time
	Finished  time.Time
	LogOffset int64
	LogURL    string
}

func runSteps(run *runs.Run, rec *runs.Record, live []runs.StepEvent, repo string) []runStepView {
	var out []runStepView
	if rec != nil {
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
				Started: step.Started, Finished: step.Finished, LogOffset: step.LogOffset,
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
	liveByNumber := make(map[int]runs.StepEvent, len(live))
	for _, ev := range live {
		liveByNumber[ev.Number] = ev
	}
	for i := range run.Steps {
		v := runStepView{Number: i + 1, Name: run.Steps[i].Name}
		if ev, ok := liveByNumber[i+1]; ok {
			v.Status = ev.Status
			v.Started, v.Finished = ev.Started, ev.Finished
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

// defaultStepLogURL picks the pane a reader should land on: the running step
// while a job is live, the first failure once it is done, otherwise the first
// step that captured output. A record with no ranges falls back to the attempt's
// full log, which is then the only output there is.
func defaultStepLogURL(steps []runStepView, repo, runID string, attempt int, allowFull bool) string {
	var running, failed, first string
	for _, step := range steps {
		if step.LogURL == "" {
			continue
		}
		if first == "" {
			first = step.LogURL
		}
		if running == "" && step.Status == runs.StatusRunning {
			running = step.LogURL
		}
		if failed == "" && step.Status == "failed" {
			failed = step.LogURL
		}
	}
	switch {
	case running != "":
		return running
	case failed != "":
		return failed
	case first != "":
		return first
	case allowFull && attempt > 0:
		return fmt.Sprintf("/%s/runs/%s/log?attempt=%d", repo, runID, attempt)
	}
	return ""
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
	arts, err := w.Runs.Artifacts(run.ID)
	if err != nil {
		w.Logger("run page %s: artifacts: %v", run.ID, err)
	}
	// One log per attempt: a job that killed two runners has three, and the one
	// somebody wants is usually the attempt that died.
	logs, err := w.Runs.AttemptLogs(run.ID)
	if err != nil {
		w.Logger("run page %s: logs: %v", run.ID, err)
	}
	// Who signed this result. The attestation names the party that did the work, not
	// the instance: a result the server wrote could only restate the row.
	att, err := w.Runs.Attestation(run.ID)
	if err != nil {
		w.Logger("run page %s: attestation: %v", run.ID, err)
	}
	signer := ""
	if att != nil {
		signer = w.who(att.Signer)
	}
	// The attempt is where the step timings and per-step log ranges live. It is
	// stored with the result, so the page needs no tree walk.
	rec, recErr := w.Runs.NewestAttempt(run.ID)
	if recErr != nil {
		w.Logger("run page %s: record: %v", run.ID, recErr)
	}
	if rec != nil && rec.Attempt != run.Attempts {
		// A requeued run is on a newer attempt; the previous attempt's step results
		// are history, reachable through its log link, not the current step list.
		rec = nil
	}
	var live []runs.StepEvent
	if run.Status == runs.StatusRunning {
		if list, liveErr := w.Runs.LiveSteps(run.ID, run.Attempts); liveErr != nil {
			w.Logger("run page %s: live steps: %v", run.ID, liveErr)
		} else {
			live = list
		}
	}
	// Whether this result counts as a check, by the same rule the gate applies. The
	// page is where somebody asks why a green run is not gating a branch, so the
	// answer belongs here rather than only in a refusal at push time.
	counts, countsWhy := false, ""
	ac, aclErr := m.ACL()
	if aclErr != nil {
		w.Logger("run page %s: acl: %v", run.ID, aclErr)
	}
	if run.Status != runs.StatusSuccess {
		countsWhy = "only a successful run counts as a check"
	} else if att == nil {
		// A finished run always has a record — the gate refuses a finish without one — so
		// this is a row that lost its evidence, not a weak result.
		countsWhy = "this run has no record of who reported it, so it cannot count as a check"
	} else if ac != nil && !ac.CanReport(att.Signer) {
		countsWhy = signer + " is not a runner for this repository, so this result does not count as a check"
	} else {
		counts = true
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
	var took time.Duration
	if !run.Started.IsZero() && !end.IsZero() && end.After(run.Started) {
		took = end.Sub(run.Started)
	}
	logAttempt := run.Attempts
	if len(logs) > 0 && run.Status != runs.StatusRunning {
		logAttempt = logs[len(logs)-1].Attempt
	}
	steps := runSteps(run, rec, live, m.Name)
	defaultLogURL := defaultStepLogURL(steps, m.Name, run.ID, logAttempt, run.Status != runs.StatusRunning)
	w.render(rw, "run", struct {
		Page
		Name          string
		Run           *runs.Run
		Steps         []runStepView
		DefaultLogURL string
		Duration      time.Duration
		Wait          time.Duration
		Artifacts     []runs.Artifact
		Logs          []runs.LogRef
		HasLog        bool
		Live          bool
		Poll          bool
		LogAttempt    int
		Attestation   *runs.Attestation
		Signer        string
		Counts        bool
		CountsWhy     string
		CanCancel     bool
		CanRerun      bool
	}{
		Page:          w.page(r, m.Name+" · run "+run.JobTitle()),
		Name:          m.Name,
		Run:           run,
		Steps:         steps,
		DefaultLogURL: defaultLogURL,
		Duration:      took,
		Wait:          run.Wait(),
		Artifacts:     arts,
		Logs:          logs,
		HasLog:        len(logs) > 0 || run.Status == runs.StatusRunning,
		Live:          run.Status == runs.StatusRunning,
		Poll:          run.Status == runs.StatusRunning,
		LogAttempt:    logAttempt,
		Attestation:   att,
		Signer:        signer,
		Counts:        counts,
		CountsWhy:     countsWhy,
		CanCancel:     canManage && (run.Status == runs.StatusQueued || (run.Status == runs.StatusRunning && !run.CancelRequested)),
		CanRerun:      canManage && run.Status != runs.StatusQueued && run.Status != runs.StatusRunning,
	}, 0)
}

// RunLiveSteps refreshes the step tabs while an attempt is running. It is a
// fragment rather than a page: the log pane and the rest of the run do not need
// to be replaced just because a step started or ended.
func (w *Web) RunLiveSteps(rw http.ResponseWriter, r *http.Request) {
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
	rec, recErr := w.Runs.NewestAttempt(run.ID)
	if recErr != nil {
		w.Logger("run steps %s: record: %v", run.ID, recErr)
	}
	if rec != nil && rec.Attempt != run.Attempts {
		rec = nil
	}
	var live []runs.StepEvent
	if run.Status == runs.StatusRunning {
		if list, liveErr := w.Runs.LiveSteps(run.ID, run.Attempts); liveErr != nil {
			w.Logger("run steps %s: live steps: %v", run.ID, liveErr)
		} else {
			live = list
		}
	}
	steps := runSteps(run, rec, live, m.Name)
	w.render(rw, "run_step_tabs", struct {
		Name          string
		Run           *runs.Run
		Steps         []runStepView
		DefaultLogURL string
		Live          bool
		Poll          bool
	}{
		Name:          m.Name,
		Run:           run,
		Steps:         steps,
		DefaultLogURL: defaultStepLogURL(steps, m.Name, run.ID, run.Attempts, run.Status != runs.StatusRunning),
		Live:          true,
		Poll:          run.Status == runs.StatusRunning,
	}, 0)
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
	counts, err := w.Runs.StatusCounts(m.Name)
	if err != nil {
		w.Logger("runs page %s: %v", m.Name, err)
		w.serverError(rw, r, "cannot read the queue: "+err.Error())
		return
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
		w.Logger("runs page %s: %v", m.Name, err)
		w.serverError(rw, r, "cannot read the queue: "+err.Error())
		return
	}
	w.render(rw, "runs", struct {
		Page
		Name     string
		Runs     []*runs.Run
		State    string
		Success  int
		Failed   int
		Error    int
		Running  int
		Queued   int
		Canceled int
		Total    int
		Pager    pager
	}{
		Page: w.page(r, m.Name+" · runs"), Name: m.Name, Runs: shown, State: state,
		Success: counts[runs.StatusSuccess], Failed: counts[runs.StatusFailed],
		Error:   counts[runs.StatusError],
		Running: counts[runs.StatusRunning], Queued: counts[runs.StatusQueued],
		Canceled: counts[runs.StatusCanceled], Total: total, Pager: pg,
	}, 0)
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
