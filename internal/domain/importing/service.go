package importing

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/reading"
)

// Step is the stage of an import that failed.
type Step int

const (
	StepFulfill Step = iota + 1
	StepStrip
	StepUpload
)

func (s Step) String() string {
	switch s {
	case StepFulfill:
		return "fulfill"
	case StepStrip:
		return "strip"
	case StepUpload:
		return "upload"
	}
	return "unknown"
}

// StepError reports the failing step of an import.
type StepError struct {
	Step Step
	// Kept is true when a pending import remains for the user to retry or discard.
	Kept bool
	// Dir is set when the downloaded book is kept in this server-side directory,
	// which is internal: log it, do not show it to the user.
	Dir string
	Err error
}

func (e *StepError) Error() string { return fmt.Sprintf("%s: %v", e.Step, e.Err) }
func (e *StepError) Unwrap() error { return e.Err }

// Service runs imports, one at a time.
type Service struct {
	drm   DRM
	shelf Shelf
	store Store
	now   func() time.Time

	mu sync.Mutex // serializes Import, Retry and Discard: the DRM tools share one Adobe activation
}

func NewService(drm DRM, shelf Shelf, store Store) *Service {
	return &Service{drm: drm, shelf: shelf, store: store, now: time.Now}
}

// Libraries lists the libraries the user can upload to.
func (s *Service) Libraries(ctx context.Context, user reading.UserID) ([]Library, error) {
	return s.shelf.Libraries(ctx, user)
}

// Import turns src, named name, into a DRM-free book in lib and returns the book's
// file name (for an ACSM, the fulfilled one). On failure after the protected file
// exists, a pending import is kept. The name is empty when the error comes before
// the book's file is known.
func (s *Service) Import(ctx context.Context, user reading.UserID, name string, lib LibraryID, src io.Reader) (string, error) {
	kind, err := KindOf(name)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	id, dir, err := s.store.Create(user)
	if err != nil {
		return "", err
	}
	fail := func(err error) error {
		_ = s.store.Delete(user, id)
		return err
	}
	// kept is for failures once a fulfilled book exists: never burn an .acsm fulfillment.
	kept := func(step Step, err error) error {
		return &StepError{Step: step, Dir: dir, Err: err}
	}

	file := filepath.Base(name)
	if err := writeFile(filepath.Join(dir, file), src); err != nil {
		return "", fail(err)
	}
	if kind == ACSM {
		book, err := s.drm.Fulfill(ctx, filepath.Join(dir, file), dir)
		if err != nil {
			return "", fail(&StepError{Step: StepFulfill, Err: err})
		}
		// Nothing is deleted here: the fulfillment succeeded, so the book may be recoverable.
		if rel, err := filepath.Rel(dir, book); err != nil || !filepath.IsLocal(rel) || filepath.Base(rel) != rel {
			return "", &StepError{Step: StepFulfill, Dir: dir, Err: fmt.Errorf("fulfilled book %q is not directly inside the import directory", book)}
		}
		file = filepath.Base(book)
	}

	p := Pending{ID: id, Name: name, Library: lib, File: file, Created: s.now()}
	if err := s.store.Save(user, p); err != nil {
		if kind == ACSM {
			return file, kept(StepFulfill, fmt.Errorf("saving the pending import: %w", err))
		}
		return "", fail(err)
	}
	return file, s.finish(ctx, user, p, dir)
}

// Retry reruns strip and upload on a kept protected file and returns the book's file
// name, like Import. It never fulfills again.
func (s *Service) Retry(ctx context.Context, user reading.UserID, id PendingID) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p, dir, err := s.store.Get(user, id)
	if err != nil {
		return "", err
	}
	return p.File, s.finish(ctx, user, p, dir)
}

// Get returns the user's pending import id, or ErrNotFound.
func (s *Service) Get(user reading.UserID, id PendingID) (Pending, error) {
	p, _, err := s.store.Get(user, id)
	return p, err
}

// Pending lists the user's pending imports, newest first.
func (s *Service) Pending(user reading.UserID) ([]Pending, error) { return s.store.List(user) }

// Discard deletes a pending import.
func (s *Service) Discard(user reading.UserID, id PendingID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store.Delete(user, id)
}

// finish strips and uploads the protected file of p, then deletes it; on failure it
// records the error in the kept pending import.
func (s *Service) finish(ctx context.Context, user reading.UserID, p Pending, dir string) error {
	protected := filepath.Join(dir, p.File)
	upload := protected

	step, err := StepStrip, error(nil)
	drmFree := filepath.Join(dir, "drmfree-"+p.File)
	var stripped bool
	if stripped, err = s.drm.Strip(ctx, protected, drmFree); err == nil {
		if stripped {
			upload = drmFree
		}
		step = StepUpload
		err = s.shelf.Upload(ctx, user, p.Library, p.File, upload)
	}
	if err == nil {
		if err := s.store.Delete(user, p.ID); err != nil {
			return fmt.Errorf("%w; removing the pending import failed: %w", ErrUploaded, err)
		}
		return nil
	}

	p.Err = err.Error()
	if saveErr := s.store.Save(user, p); saveErr != nil {
		return fmt.Errorf("%w (saving the pending import: %v)", &StepError{Step: step, Kept: true, Err: err}, saveErr)
	}
	return &StepError{Step: step, Kept: true, Err: err}
}

func writeFile(path string, src io.Reader) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	_, err = io.Copy(f, src)
	return err
}
