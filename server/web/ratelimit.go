package web

// Rate limits for the authentication surface.
//
// The passkey ceremonies are the only endpoints an anonymous client can make the
// instance work on: an assertion costs elliptic-curve verification, a begin costs
// a WebAuthn challenge and a row in the ceremony map, and registration writes an
// account. They are also the endpoints worth guessing against. Everything else on
// the web is a session-authenticated read or a CSRF-guarded write.
//
// The limiter is a fixed window per key: a counter and the moment it resets. That
// is coarse compared with a bucket, but it is one number per address per minute,
// it cannot drift, and the size of the map is bounded by sweeping expired entries
// every time the table grows. Two keys are used: the client address, and the
// account name a begin request claims. The address bound is what stops a spray
// from one host; the account bound is what stops a slow guess at one name from
// many hosts from getting a faster answer than the same guess from one.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Ceremony begins per address and per minute. A person signing in does one;
	// a client retrying a flaky authenticator does a handful.
	authBeginsPerAddress = 20
	// Ceremony begins per account name and per minute. An account with a working
	// passkey never needs more than a few.
	authBeginsPerAccount = 10
	// Ceremony finishes per address and per minute. A finish is one signature
	// verification, and a browser may retry it.
	authFinishesPerAddress = 60
	// Registrations per address and per minute. Each one writes an account, so the
	// budget is small even for a public instance.
	registrationsPerAddress = 5
	// authLimitWindow is the window every budget above is counted in.
	authLimitWindow = time.Minute
	// defaultContributorWritesPerHour bounds an untrusted account's browser writes
	// (issues, comments, requests, labels, state changes). A person discussing never
	// comes near it; a script posting in a loop does. Trusted roles are not
	// budgeted at all; see writeBudgeted.
	defaultContributorWritesPerHour = 300
	// maxLimitKeys bounds the table. Keys are addresses and account names; the
	// sweep drops the ones whose window has passed, and a table past this size is
	// cleared rather than grown, because the alternative is memory an anonymous
	// client chooses.
	maxLimitKeys = 1 << 16
	// limitSweepEvery bounds how long expired keys can sit in the table before a
	// sweep. Without it a table below the cap is only swept when it becomes full,
	// so a client can grow it one key at a time for as long as it likes.
	limitSweepEvery = 1024
	// maxRateKeyBytes bounds what one key can add to the table. Account names and
	// addresses are short; a key longer than this is hashed so a client-supplied
	// string cannot decide how much memory the map holds.
	maxRateKeyBytes = 256
	// maxClientAddressBytes bounds the proxy header before it is used as a key or
	// written to the log. The header is client-influenced when a proxy does not
	// replace it, and the rate limit is not the place to trust its length.
	maxClientAddressBytes = 64
)

// rateLimiter counts events per key inside one window.
type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	now    func() time.Time
	m      map[string]*rateEntry
}

type rateEntry struct {
	count int
	until time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, now: time.Now, m: map[string]*rateEntry{}}
}

// allow records one attempt for key and reports whether it is inside the budget.
// When it is not, the second result is how long the caller should wait.
func (l *rateLimiter) allow(key string) (bool, time.Duration) {
	if l == nil || l.limit <= 0 || key == "" {
		return true, 0
	}
	key = rateKey(key)
	now := l.now().UTC()
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.m[key]; ok && now.Before(e.until) {
		if e.count >= l.limit {
			return false, e.until.Sub(now)
		}
		e.count++
		return true, 0
	}
	if len(l.m) >= maxLimitKeys || (len(l.m) > 0 && len(l.m)%limitSweepEvery == 0) {
		l.sweep(now)
	}
	l.m[key] = &rateEntry{count: 1, until: now.Add(l.window)}
	return true, 0
}

// sweep drops expired entries. It is called when the table is full, so the work is
// proportional to the number of keys a client made us remember.
func (l *rateLimiter) sweep(now time.Time) {
	for k, e := range l.m {
		if !now.Before(e.until) {
			delete(l.m, k)
		}
	}
	if len(l.m) >= maxLimitKeys {
		// Still full of live windows: start over. A client that forced this has
		// already spent the requests, and the alternative is unbounded memory.
		l.m = map[string]*rateEntry{}
	}
}

// authLimits is the set of budgets the authentication handlers share.
type authLimits struct {
	beginAddress *rateLimiter
	beginAccount *rateLimiter
	finish       *rateLimiter
	register     *rateLimiter
	// write bounds an untrusted account's repository writes for an hour. It is
	// keyed by the account rather than the address, because the account is what a
	// write is attributed to and because one person may use two browsers.
	write *rateLimiter
}

func newAuthLimits(writesPerHour int) authLimits {
	if writesPerHour <= 0 {
		writesPerHour = defaultContributorWritesPerHour
	}
	return authLimits{
		beginAddress: newRateLimiter(authBeginsPerAddress, authLimitWindow),
		beginAccount: newRateLimiter(authBeginsPerAccount, authLimitWindow),
		finish:       newRateLimiter(authFinishesPerAddress, authLimitWindow),
		register:     newRateLimiter(registrationsPerAddress, authLimitWindow),
		write:        newRateLimiter(writesPerHour, time.Hour),
	}
}

// limitForm is limit for a form post: the refusal is a plain-text answer a browser
// form can display, not a JSON error.
func (w *Web) limitForm(rw http.ResponseWriter, r *http.Request, l *rateLimiter, key string) bool {
	ok, wait := l.allow(key)
	if ok {
		return true
	}
	seconds := int(wait.Seconds() + 0.5)
	if seconds < 1 {
		seconds = 1
	}
	rw.Header().Set("Retry-After", strconv.Itoa(seconds))
	if w.Logger != nil {
		w.Logger("write limit: %s %s by %s", r.Method, loggablePath(r.URL.Path), key)
	}
	http.Error(rw, fmt.Sprintf("you are writing too quickly; try again in %d second(s)", seconds),
		http.StatusTooManyRequests)
	return false
}

// rateKey bounds the key that reaches the map. A short key is stored as written
// so the common case stays readable in a test or a trace; a longer one is hashed
// to a fixed size so its length cannot become the table's memory use.
func rateKey(key string) string {
	if len(key) <= maxRateKeyBytes {
		return key
	}
	sum := sha256.Sum256([]byte(key))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// clientAddress is the key the address budgets count under. Behind a trusted proxy
// the configured header is the client; without one it is the connection. The same
// header drives the anonymous Git transport's per-client limit, so an instance
// with a proxy sets it once and both surfaces follow.
func (w *Web) clientAddress(r *http.Request) string {
	if w.Cfg != nil {
		if header := strings.TrimSpace(w.Cfg.GitHTTPClientIPHeader); header != "" {
			if v := strings.TrimSpace(r.Header.Get(header)); v != "" {
				// X-Forwarded-For grows left to right and the leftmost entry is the
				// client; a value that is a list is split rather than used whole.
				if i := strings.IndexByte(v, ','); i >= 0 {
					v = strings.TrimSpace(v[:i])
				}
				if len(v) > maxClientAddressBytes {
					v = v[:maxClientAddressBytes]
				}
				return v
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// limit answers 429 when the budget for key is used up and reports whether the
// handler should continue. The message says how long to wait, because a limit
// nobody can see is a wall.
func (w *Web) limit(rw http.ResponseWriter, r *http.Request, l *rateLimiter, key string) bool {
	ok, wait := l.allow(key)
	if ok {
		return true
	}
	seconds := int(wait.Seconds() + 0.5)
	if seconds < 1 {
		seconds = 1
	}
	rw.Header().Set("Retry-After", strconv.Itoa(seconds))
	if w.Logger != nil {
		w.Logger("auth limit: %s %s from %s", r.Method, loggablePath(r.URL.Path), w.clientAddress(r))
	}
	w.noStore(rw)
	writeJSONError(rw, http.StatusTooManyRequests,
		fmt.Sprintf("too many attempts; try again in %d second(s)", seconds))
	return false
}
