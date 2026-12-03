package hub

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// PollFunc polls the user's sources once, as the periodic poll does.
type PollFunc func(ctx context.Context, user reading.UserID) error

// PollRun is the state of a user's latest manual poll; zero when none ran
// since the server started.
type PollRun struct {
	Running           bool
	Started, Finished time.Time
	Err               string // cut to MaxPollErrorLen; empty when it succeeded
}

// ManualPolls runs the polls a user asks for, in the background, one at a time
// per user. It keeps only the latest run of each user, in memory.
type ManualPolls struct {
	ctx context.Context // the server's: cancelled at shutdown
	run PollFunc
	log *slog.Logger
	now func() time.Time

	mu     sync.Mutex
	runs   map[reading.UserID]PollRun
	closed bool // set by Wait: no poll starts after it
	wg     sync.WaitGroup
}

func NewManualPolls(ctx context.Context, run PollFunc, log *slog.Logger) *ManualPolls {
	return &ManualPolls{ctx: ctx, run: run, log: log, now: time.Now, runs: map[reading.UserID]PollRun{}}
}

// Start starts a poll of user's sources unless one is already running for user
// or the server is shutting down; it reports whether it started one.
func (m *ManualPolls) Start(user reading.UserID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.runs[user].Running || m.closed {
		return false
	}
	started := m.now()
	m.runs[user] = PollRun{Running: true, Started: started}
	m.log.Info("manual poll started", "user", user, "trigger", "web")
	m.wg.Go(func() {
		err := m.run(m.ctx, user)
		m.mu.Lock()
		defer m.mu.Unlock()
		r := PollRun{Started: started, Finished: m.now()}
		attrs := []any{"user", user, "trigger", "web", "duration", r.Finished.Sub(started)}
		if err != nil {
			r.Err = truncate(err.Error(), MaxPollErrorLen)
			m.log.Error("manual poll failed", append(attrs, "err", err)...)
		} else {
			m.log.Info("manual poll finished", attrs...)
		}
		m.runs[user] = r
	})
	return true
}

// ManualPollShown is how long a finished manual poll stays in Last: past it,
// the sources' own statuses say more.
const ManualPollShown = 5 * time.Minute

// Last returns user's latest manual poll, zero once it finished ManualPollShown ago.
func (m *ManualPolls) Last(user reading.UserID) PollRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.runs[user]
	if !r.Running && !r.Finished.IsZero() && m.now().Sub(r.Finished) >= ManualPollShown {
		return PollRun{}
	}
	return r
}

// Wait waits for the running polls to return; Start starts none afterwards.
func (m *ManualPolls) Wait() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.wg.Wait()
}
