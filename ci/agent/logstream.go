package agent

// The attempt log is streamed to the server while the job runs, over the same
// runner channel that carries leases and heartbeats. The spool file is the source:
// the streamer reads new bytes from it and sends chunks; the file still bounds the
// log and still holds the step offsets.

import (
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	// logChunk is how much log one message carries. The JSON encoding adds base64,
	// and the control channel's line bound has room for this plus a record.
	logChunk = 128 << 10
	// logPoll is how often the streamer looks for new bytes. It is a reading
	// latency, not a durability interval: the bytes are already in the file.
	logPoll = 100 * time.Millisecond
)

type logStream struct {
	s     *runnerSession
	job   *runnerJob
	log   *spool
	stopc chan struct{}
	done  chan struct{}
	err   error
}

func (s *runnerSession) startLogStream(job *runnerJob, log *spool) *logStream {
	l := &logStream{s: s, job: job, log: log, stopc: make(chan struct{}), done: make(chan struct{})}
	go l.run()
	return l
}

func (l *logStream) run() {
	defer close(l.done)
	f, err := os.Open(l.log.Path())
	if err != nil {
		l.err = err
		return
	}
	defer f.Close()
	ticker := time.NewTicker(logPoll)
	defer ticker.Stop()
	offset := int64(0)
	for {
		select {
		case <-l.stopc:
			l.send(f, &offset) // one last pass after seal wrote the truncation note
			return
		case <-ticker.C:
			if !l.send(f, &offset) {
				return
			}
		}
	}
}

func (l *logStream) send(f *os.File, offset *int64) bool {
	size := l.log.Len()
	for *offset < size {
		n := min(int64(logChunk), size-*offset)
		buf := make([]byte, n)
		if _, err := f.ReadAt(buf, *offset); err != nil {
			l.err = err
			return false
		}
		rep, err := l.s.call(runnerRequest{
			Op: "log", Run: l.job.ID,
			Log: &runnerLogChunk{Attempt: l.job.Attempt, Offset: *offset, Data: buf},
		})
		if err != nil {
			l.err = err
			return false
		}
		if rep.Error != "" {
			l.err = errors.New(rep.Error)
			return false
		}
		if !rep.OK {
			l.err = errors.New("the server refused the log chunk")
			return false
		}
		if rep.LogSize != *offset+n {
			l.err = fmt.Errorf("the server has %d log bytes, expected %d", rep.LogSize, *offset+n)
			return false
		}
		*offset += n
	}
	return true
}

// drain stops after the final bytes and returns the first error. finish calls it
// after sealing the spool and before sending the record, so the record's log size
// describes bytes the server already has.
func (l *logStream) drain() error {
	l.stop()
	return l.err
}

func (l *logStream) stop() {
	select {
	case <-l.stopc:
	default:
		close(l.stopc)
	}
	<-l.done
}
