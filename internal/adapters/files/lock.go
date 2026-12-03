package files

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

// lockRetry is how often Lock tries again while the lock is held elsewhere.
const lockRetry = 200 * time.Millisecond

// Lock waits, until ctx is done, for an exclusive lock on the file at path,
// created if missing, and returns its release. The lock belongs to the open
// file: two Locks exclude each other within one process as across processes,
// and a process that dies releases its lock.
func Lock(ctx context.Context, path string) (unlock func() error, err error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o640)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f.Close, nil // closing the file releases the lock
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(lockRetry):
		}
	}
}
