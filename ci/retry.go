package ci

import (
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Retry is a job's bounded automatic retry policy. MaxAttempts is the total number
// of physical attempts, including the first one; Backoff is the delay before the
// first retry and doubles for each later failed attempt, capped at MaxRetryBackoff.
//
// A retry is deliberately about one whole job attempt, not a step: a job is the
// unit Vole leases, records and pins. Steps that perform side effects must still be
// idempotent because a failed run may have completed part of its work before the
// next attempt starts.
type Retry struct {
	MaxAttempts int
	Backoff     time.Duration
}

// rawRetry accepts `retry:` as a mapping with max-attempts and backoff. Set records
// that the key was present so a null or missing mapping cannot silently mean "no
// retry".
type rawRetry struct {
	Set         bool
	MaxAttempts *int
	Backoff     string
}

func (r *rawRetry) UnmarshalYAML(node *yaml.Node) error {
	r.Set = true
	if node.Tag == "!!null" || node.Kind != yaml.MappingNode {
		return fmt.Errorf("expects a mapping like {max-attempts: 3, backoff: 30s}")
	}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i].Value
		value := node.Content[i+1]
		switch key {
		case "max-attempts":
			if value.Tag == "!!null" {
				return fmt.Errorf("max-attempts is required")
			}
			var n int
			if err := value.Decode(&n); err != nil {
				return fmt.Errorf("max-attempts: %w", err)
			}
			r.MaxAttempts = &n
		case "backoff":
			if value.Tag == "!!null" {
				return fmt.Errorf("backoff cannot be null")
			}
			if err := value.Decode(&r.Backoff); err != nil {
				return fmt.Errorf("backoff: %w", err)
			}
		default:
			return fmt.Errorf("field %s is not a known key here", key)
		}
	}
	return nil
}

// parseRetry validates one job retry block. The first attempt is not a retry, so
// max-attempts must be at least 1; values above MaxRetryAttempts are refused because
// retries are bounded infrastructure recovery.
func parseRetry(raw rawRetry, where string, bad func(string, ...any)) *Retry {
	if !raw.Set {
		return nil
	}
	if raw.MaxAttempts == nil {
		bad("%s.max-attempts is required (1-%d)", where, MaxRetryAttempts)
		return nil
	}
	if *raw.MaxAttempts < 1 || *raw.MaxAttempts > MaxRetryAttempts {
		bad("%s.max-attempts: %d is outside 1-%d", where, *raw.MaxAttempts, MaxRetryAttempts)
		return nil
	}
	backoff := DefaultRetryBackoff
	if text := strings.TrimSpace(raw.Backoff); text != "" {
		d, err := time.ParseDuration(text)
		switch {
		case err != nil:
			bad("%s.backoff: %q is not a duration (try 30s, 5m, 1h)", where, text)
			return nil
		case d < time.Second:
			bad("%s.backoff: must be at least 1s", where)
			return nil
		case d > MaxRetryBackoff:
			bad("%s.backoff: %s exceeds the %s limit", where, d, MaxRetryBackoff)
			return nil
		default:
			backoff = d
		}
	}
	return &Retry{MaxAttempts: *raw.MaxAttempts, Backoff: backoff}
}

// RetryDelay is how long Vole waits after a failed attempt before trying again.
// failedAttempt is the 1-based number of the attempt that just failed. The delay
// doubles per failure and is capped at MaxRetryBackoff.
func RetryDelay(backoff time.Duration, failedAttempt int) time.Duration {
	if backoff <= 0 {
		backoff = DefaultRetryBackoff
	}
	if backoff > MaxRetryBackoff {
		backoff = MaxRetryBackoff
	}
	if failedAttempt < 1 {
		failedAttempt = 1
	}
	delay := backoff
	for i := 1; i < failedAttempt; i++ {
		if delay >= MaxRetryBackoff/2 {
			return MaxRetryBackoff
		}
		delay *= 2
	}
	if delay > MaxRetryBackoff {
		return MaxRetryBackoff
	}
	return delay
}
