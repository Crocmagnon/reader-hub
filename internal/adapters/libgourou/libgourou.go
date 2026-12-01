// Package libgourou removes Adobe DRM by running libgourou's command-line tools.
package libgourou

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Crocmagnon/reader-hub/internal/domain/importing"
)

var _ importing.DRM = Tools{}

// progress is acsmdownloader's download counter, which would fill the error's tail.
var progress = regexp.MustCompile(`Download \d+%\r?`)

const (
	deviceFile     = "device.xml"
	activationFile = "activation.xml"
	keyFile        = "devicesalt"
	maxStderr      = 500
)

// Tools runs acsmdownloader and adept_remove with the credentials found in Dir.
type Tools struct {
	Dir        string        // the working copy: device.xml, activation.xml, devicesalt
	Downloader string        // default "acsmdownloader"
	Remover    string        // default "adept_remove"
	Timeout    time.Duration // per call; default 3 * time.Minute
}

func (t Tools) run(ctx context.Context, bin, def string, args ...string) error {
	if bin == "" {
		bin = def
	}
	timeout := t.Timeout
	if timeout == 0 {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	creds := []string{
		"-d", filepath.Join(t.Dir, deviceFile),
		"-a", filepath.Join(t.Dir, activationFile),
		"-k", filepath.Join(t.Dir, keyFile),
	}
	var output bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, append(creds, args...)...)
	cmd.Stdout, cmd.Stderr = &output, &output // libgourou prints exceptions to stdout too
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(progress.ReplaceAllString(output.String(), ""))
		if len(msg) > maxStderr {
			msg = msg[len(msg)-maxStderr:]
		}
		return fmt.Errorf("%s: %w: %s", filepath.Base(bin), err, msg)
	}
	return nil
}

// Fulfill downloads the book an ACSM describes into the empty directory outDir and returns its path.
func (t Tools) Fulfill(ctx context.Context, acsm, outDir string) (string, error) {
	if err := t.run(ctx, t.Downloader, "acsmdownloader", "-O", outDir, acsm); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		return "", err
	}
	var books []string
	for _, e := range entries {
		if k, err := importing.KindOf(e.Name()); err == nil && k != importing.ACSM {
			books = append(books, filepath.Join(outDir, e.Name()))
		}
	}
	if len(books) != 1 {
		return "", fmt.Errorf("expected one book in the download, found %d", len(books))
	}
	return books[0], nil
}

// Strip writes a DRM-free copy of in to out. It returns false, without running any tool,
// when in carries no Adobe DRM.
func (t Tools) Strip(ctx context.Context, in, out string) (bool, error) {
	kind, err := importing.KindOf(in)
	if err != nil {
		return false, err
	}
	var protected bool
	switch kind {
	case importing.EPUB:
		protected, err = epubProtected(in)
	case importing.PDF:
		protected, err = pdfProtected(in)
	default:
		return false, importing.ErrUnsupported
	}
	if err != nil || !protected {
		return false, err
	}
	if err := t.run(ctx, t.Remover, "adept_remove", "-o", out, in); err != nil {
		return false, err
	}
	return true, nil
}

func epubProtected(path string) (bool, error) {
	r, err := zip.OpenReader(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = r.Close() }()
	for _, f := range r.File {
		if f.Name == "META-INF/rights.xml" {
			return true, nil
		}
	}
	return false, nil
}

func pdfProtected(path string) (bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return bytes.Contains(b, []byte("EBX_HANDLER")), nil
}

// Prepare copies the credentials into dir (0700, files 0600) if dir does not exist.
// If dir exists and a source differs from its copy, warn is true: the copy is kept.
func Prepare(dir, device, activation, key string) (warn bool, err error) {
	files := map[string]string{deviceFile: device, activationFile: activation, keyFile: key}
	if _, err := os.Stat(dir); err == nil {
		for name, src := range files {
			want, err := os.ReadFile(src)
			if err != nil {
				return false, err
			}
			if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(got, want) {
				warn = true
			}
		}
		return warn, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	for name, src := range files {
		if err := copyFile(src, filepath.Join(dir, name)); err != nil {
			_ = os.RemoveAll(dir)
			return false, err
		}
	}
	return false, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
