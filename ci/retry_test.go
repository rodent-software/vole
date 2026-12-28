package ci

import (
	"strings"
	"testing"
	"time"
)

func TestJobRetryIsParsedAndPinned(t *testing.T) {
	t.Parallel()
	body := `version: 1
jobs:
  notify:
    image-file: verify
    guest: linux-amd64
    retry:
      max-attempts: 4
      backoff: 45s
    steps:
      - run: ./notify.sh
  plain:
    image-file: verify
    guest: linux-amd64
    steps:
      - run: echo hi
`
	wf, problems := Parse("w.yaml", body)
	if len(problems) > 0 {
		t.Fatalf("rejected: %v", problems)
	}
	byID := map[string]Job{}
	for _, job := range wf.Jobs {
		byID[job.ID] = job
	}
	if got := byID["notify"].Retry; got == nil || got.MaxAttempts != 4 || got.Backoff != 45*time.Second {
		t.Fatalf("notify retry = %+v", got)
	}
	if got := byID["plain"].Retry; got != nil {
		t.Fatalf("plain retry = %+v, want nil", got)
	}
}

func TestJobRetryDefaultsBackoff(t *testing.T) {
	t.Parallel()
	body := `version: 1
jobs:
  notify:
    image-file: verify
    guest: linux-amd64
    retry:
      max-attempts: 2
    steps:
      - run: echo hi
`
	wf, problems := Parse("w.yaml", body)
	if len(problems) > 0 {
		t.Fatalf("rejected: %v", problems)
	}
	if got := wf.Jobs[0].Retry; got == nil || got.Backoff != DefaultRetryBackoff {
		t.Fatalf("retry = %+v, want default backoff", got)
	}
}

func TestJobRetryIsValidated(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ retry, want string }{
		"null":          {"retry:", "expects a mapping"},
		"missing max":   {"retry:\n      backoff: 30s", "max-attempts is required"},
		"zero attempts": {"retry:\n      max-attempts: 0", "outside 1-10"},
		"too many":      {"retry:\n      max-attempts: 11", "outside 1-10"},
		"unknown key":   {"retry:\n      max-attempts: 2\n      retries: 2", "not a known key"},
		"bad duration":  {"retry:\n      max-attempts: 2\n      backoff: soon", "is not a duration"},
		"too short":     {"retry:\n      max-attempts: 2\n      backoff: 500ms", "at least 1s"},
		"too long":      {"retry:\n      max-attempts: 2\n      backoff: 2h", "exceeds"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			body := "version: 1\njobs:\n  j:\n    image-file: verify\n    guest: linux-amd64\n    " +
				tc.retry + "\n    steps:\n      - run: echo hi\n"
			_, problems := Parse("w.yaml", body)
			if len(problems) == 0 {
				t.Fatalf("%s was accepted", name)
			}
			if !strings.Contains(strings.Join(problems, "\n"), tc.want) {
				t.Fatalf("problems = %v; want one mentioning %q", problems, tc.want)
			}
		})
	}
}

func TestRetryDelayDoublesAndCaps(t *testing.T) {
	t.Parallel()
	cases := []struct {
		backoff  time.Duration
		attempt  int
		expected time.Duration
	}{
		{30 * time.Second, 1, 30 * time.Second},
		{30 * time.Second, 2, time.Minute},
		{30 * time.Second, 3, 2 * time.Minute},
		{30 * time.Second, 10, MaxRetryBackoff},
		{10 * time.Minute, 5, MaxRetryBackoff},
		{2 * time.Hour, 1, MaxRetryBackoff},
		{0, 1, DefaultRetryBackoff},
	}
	for _, tc := range cases {
		got := RetryDelay(tc.backoff, tc.attempt)
		if got != tc.expected {
			t.Errorf("RetryDelay(%s, %d) = %s, want %s", tc.backoff, tc.attempt, got, tc.expected)
		}
		if got > MaxRetryBackoff {
			t.Errorf("RetryDelay(%s, %d) exceeded cap: %s", tc.backoff, tc.attempt, got)
		}
	}
}
