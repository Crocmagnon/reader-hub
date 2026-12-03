package hub

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// blockingPoll is a PollFunc that waits for release and returns its error.
type blockingPoll struct {
	started chan reading.UserID
	release chan error
}

func newBlockingPoll() *blockingPoll {
	return &blockingPoll{started: make(chan reading.UserID, 10), release: make(chan error)}
}

func (b *blockingPoll) run(ctx context.Context, user reading.UserID) error {
	b.started <- user
	select {
	case err := <-b.release:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func newManualPolls(t *testing.T, run PollFunc) (*ManualPolls, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	clock := t0
	m := NewManualPolls(t.Context(), run, slog.New(slog.NewTextHandler(&logs, nil)))
	m.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	return m, &logs
}

func TestManualPolls_RunsInTheBackgroundAndRecordsSuccess(t *testing.T) {
	poll := newBlockingPoll()
	m, logs := newManualPolls(t, poll.run)
	if got := m.Last("a"); got != (PollRun{}) {
		t.Fatalf("before any poll: %+v, want zero", got)
	}
	if !m.Start("a") {
		t.Fatal("Start returned false with no poll running")
	}
	if got := <-poll.started; got != "a" {
		t.Fatalf("polled %q, want a", got)
	}
	if got := m.Last("a"); !got.Running || got.Started.IsZero() || !got.Finished.IsZero() {
		t.Fatalf("while running: %+v", got)
	}
	poll.release <- nil
	m.Wait()
	got := m.Last("a")
	if got.Running || got.Finished.IsZero() || !got.Finished.After(got.Started) || got.Err != "" {
		t.Fatalf("after success: %+v", got)
	}
	for _, want := range []string{"manual poll started", "manual poll finished", "user=a", "trigger=web", "duration="} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs miss %q:\n%s", want, logs)
		}
	}
}

func TestManualPolls_OnePerUserAtATime(t *testing.T) {
	poll := newBlockingPoll()
	m, _ := newManualPolls(t, poll.run)
	m.Start("a")
	<-poll.started
	if m.Start("a") {
		t.Fatal("second Start for a started a poll while one runs")
	}
	if !m.Start("b") {
		t.Fatal("Start for b refused while only a runs")
	}
	<-poll.started
	poll.release <- nil
	poll.release <- nil
	for deadline := time.Now().Add(5 * time.Second); m.Last("a").Running || m.Last("b").Running; {
		if time.Now().After(deadline) {
			t.Fatal("the polls did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	if len(poll.started) != 0 {
		t.Fatalf("%d extra polls ran", len(poll.started))
	}
	if !m.Start("a") {
		t.Fatal("Start refused once the previous poll finished")
	}
	<-poll.started
	poll.release <- nil
	m.Wait()
	if m.Start("a") {
		t.Fatal("Start started a poll after Wait")
	}
}

func TestManualPolls_RecordsAndLogsTheError(t *testing.T) {
	poll := newBlockingPoll()
	m, logs := newManualPolls(t, poll.run)
	m.Start("a")
	<-poll.started
	poll.release <- errors.New("user a: readeck: " + strings.Repeat("x", 300))
	m.Wait()
	got := m.Last("a")
	if got.Running || got.Finished.IsZero() || !strings.HasPrefix(got.Err, "user a: readeck: x") {
		t.Fatalf("after failure: %+v", got)
	}
	if n := len([]rune(got.Err)); n != MaxPollErrorLen {
		t.Errorf("error is %d runes, want it cut to %d", n, MaxPollErrorLen)
	}
	if !strings.Contains(logs.String(), "level=ERROR msg=\"manual poll failed\"") {
		t.Errorf("no error logged:\n%s", logs)
	}
}

func TestManualPolls_ForgetsAFinishedPollAfterAWhile(t *testing.T) {
	for _, err := range []error{nil, errors.New("boom")} {
		poll := newBlockingPoll()
		m := NewManualPolls(t.Context(), poll.run, slog.New(slog.DiscardHandler))
		clock := t0
		m.now = func() time.Time { return clock }
		m.Start("a")
		<-poll.started
		clock = clock.Add(time.Hour) // a long poll is shown while it runs
		if !m.Last("a").Running {
			t.Fatal("a running poll is forgotten")
		}
		poll.release <- err
		m.Wait()
		clock = clock.Add(ManualPollShown - time.Second)
		if m.Last("a").Finished.IsZero() {
			t.Fatalf("poll ending with %v forgotten before %v", err, ManualPollShown)
		}
		clock = clock.Add(time.Second)
		if got := m.Last("a"); got != (PollRun{}) {
			t.Fatalf("poll ending with %v still shown after %v: %+v", err, ManualPollShown, got)
		}
	}
}

func TestManualPolls_StopsWithItsContext(t *testing.T) {
	poll := newBlockingPoll()
	ctx, cancel := context.WithCancel(t.Context())
	m := NewManualPolls(ctx, poll.run, slog.New(slog.DiscardHandler))
	m.Start("a")
	<-poll.started
	cancel()
	m.Wait()
	if got := m.Last("a"); got.Running || !strings.Contains(got.Err, "context canceled") {
		t.Fatalf("after cancel: %+v", got)
	}
}
