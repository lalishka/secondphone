package server

import (
	"sync"
	"time"
)

// limitLogEvery is how often one limit may write a line about one phone.
const limitLogEvery = time.Minute

// The limits as the operator knows them: by flag name.
const (
	limitConns         = "-max-conns"
	limitConnsPerIP    = "-max-conns-per-ip"
	limitStreams       = "-max-streams"
	limitMadeRoom      = "-max-streams, resting connections closed for new ones"
	limitStreamsPerIP  = "-max-streams-per-ip"
	limitPhones        = "-max-phones"
	limitRegistrations = "-registrations-per-ip-hour"
	limitNewKeys       = "new keys per hour, relay-wide"
	limitOrdersPhone   = "second CA orders per phone and day"
	limitOrdersIP      = "second CA orders per IP and hour"
	limitOrders        = "second CA orders per hour, relay-wide"
	limitRenewals      = "second CA renewals per hour, relay-wide"
)

// limitLog says which limit turned something away, without flooding the log:
// the first time at once, then one line per window with the count. It is never
// given an IP address, so none can end up in the log.
type limitLog struct {
	logf  func(format string, args ...any)
	every time.Duration

	mu   sync.Mutex
	more map[limitHit]int // hits since the last line; a key is present while its window runs
}

// limitHit is what lines are grouped by. phone is empty when no online phone
// is known: a name a stranger made up must not get a line of its own.
type limitHit struct{ limit, phone string }

func (l *limitLog) hit(limit, id string) {
	k := limitHit{limit, id}
	l.mu.Lock()
	if n, running := l.more[k]; running {
		l.more[k] = n + 1
		l.mu.Unlock()
		return
	}
	if l.more == nil {
		l.more = map[limitHit]int{}
	}
	l.more[k] = 0
	l.mu.Unlock()
	l.logf("limit reached %s%s", limit, k.suffix())
	time.AfterFunc(l.every, func() { l.next(k) })
}

// next ends a window: it reports what came in meanwhile and starts another
// one, or forgets the key when nothing did.
func (l *limitLog) next(k limitHit) {
	l.mu.Lock()
	n := l.more[k]
	if n == 0 {
		delete(l.more, k)
		l.mu.Unlock()
		return
	}
	l.more[k] = 0
	l.mu.Unlock()
	l.logf("limit reached %s%s: %d more in the last %v", k.limit, k.suffix(), n, l.every)
	time.AfterFunc(l.every, func() { l.next(k) })
}

func (k limitHit) suffix() string {
	if k.phone == "" {
		return ""
	}
	return " phone " + short(k.phone)
}
