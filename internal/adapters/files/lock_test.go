package files

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestLock_ExcludesASecondHolderUntilReleased(t *testing.T) {
	path := filepath.Join(t.TempDir(), "poll.lock")
	unlock, err := Lock(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan func() error)
	go func() {
		u, err := Lock(t.Context(), path)
		if err != nil {
			t.Error(err)
		}
		acquired <- u
	}()
	select {
	case <-acquired:
		t.Fatal("second Lock acquired while the first is held")
	case <-time.After(3 * lockRetry):
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	select {
	case u := <-acquired:
		if err := u(); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second Lock still waiting after the release")
	}
}

func TestLock_StopsWaitingWithItsContext(t *testing.T) {
	path := filepath.Join(t.TempDir(), "poll.lock")
	unlock, err := Lock(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unlock() }()
	ctx, cancel := context.WithTimeout(t.Context(), 3*lockRetry)
	defer cancel()
	if _, err := Lock(ctx, path); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Lock on a held lock = %v, want the context's error", err)
	}
}
