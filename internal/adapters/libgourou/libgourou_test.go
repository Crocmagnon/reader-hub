package libgourou

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fake(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func write(t *testing.T, path string, b []byte, perm os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, b, perm); err != nil {
		t.Fatal(err)
	}
}

func writeZip(t *testing.T, name string, files ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for _, n := range files {
		if _, err := w.Create(n); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFulfill_FindsTitledOutput(t *testing.T) {
	dir := "/work"
	script := `case "$*" in "-d /work/device.xml -a /work/activation.xml -k /work/devicesalt -O $8 book.acsm") ;; *) echo "bad args: $*" >&2; exit 2;; esac
touch "$8/Le Comte de Monte‑Cristo.epub"`
	tools := Tools{Dir: dir, Downloader: fake(t, script)}
	out := t.TempDir()
	got, err := tools.Fulfill(context.Background(), "book.acsm", out)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(out, "Le Comte de Monte‑Cristo.epub"); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestFulfill_Failure(t *testing.T) {
	tools := Tools{Dir: "/w", Downloader: fake(t, "echo E_GOOGLE_DEVICE_LIMIT_REACHED >&2; exit 1")}
	_, err := tools.Fulfill(context.Background(), "b.acsm", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "E_GOOGLE_DEVICE_LIMIT_REACHED") {
		t.Fatalf("err = %v", err)
	}
}

func TestFulfill_NoOutput(t *testing.T) {
	tools := Tools{Dir: "/w", Downloader: fake(t, "exit 0")}
	if _, err := tools.Fulfill(context.Background(), "b.acsm", t.TempDir()); err == nil {
		t.Fatal("expected error")
	}
}

func TestStrip_UnprotectedEPUB(t *testing.T) {
	tools := Tools{Dir: "/w", Remover: fake(t, "echo must not run >&2; exit 1")}
	in := writeZip(t, "a.epub", "mimetype", "META-INF/container.xml")
	got, err := tools.Strip(context.Background(), in, filepath.Join(t.TempDir(), "out.epub"))
	if err != nil || got {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestStrip_ProtectedEPUB(t *testing.T) {
	// args: -d D -a A -k K -o OUT IN
	tools := Tools{Dir: "/w", Remover: fake(t, `cp "$9" "$8"`)}
	in := writeZip(t, "a.epub", "mimetype", "META-INF/rights.xml")
	out := filepath.Join(t.TempDir(), "out.epub")
	got, err := tools.Strip(context.Background(), in, out)
	if err != nil || !got {
		t.Fatalf("got %v, %v", got, err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err)
	}
}

func TestStrip_PDF(t *testing.T) {
	tools := Tools{Dir: "/w", Remover: fake(t, `cp "$9" "$8"`)}
	dir := t.TempDir()
	plain, prot := filepath.Join(dir, "a.pdf"), filepath.Join(dir, "b.pdf")
	write(t, plain, []byte("%PDF-1.4 hello"), 0o644)
	write(t, prot, []byte("%PDF-1.4 /Filter/EBX_HANDLER"), 0o644)
	if got, err := tools.Strip(context.Background(), plain, filepath.Join(dir, "o1.pdf")); err != nil || got {
		t.Fatalf("plain: %v, %v", got, err)
	}
	if got, err := tools.Strip(context.Background(), prot, filepath.Join(dir, "o2.pdf")); err != nil || !got {
		t.Fatalf("protected: %v, %v", got, err)
	}
}

func TestPrepare(t *testing.T) {
	src := t.TempDir()
	paths := [3]string{}
	for i, n := range []string{"d", "a", "k"} {
		paths[i] = filepath.Join(src, n)
		write(t, paths[i], []byte(n), 0o644)
	}
	dir := filepath.Join(t.TempDir(), "work")
	warn, err := Prepare(dir, paths[0], paths[1], paths[2])
	if err != nil || warn {
		t.Fatalf("fresh: %v, %v", warn, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "activation.xml")); string(b) != "a" {
		t.Fatalf("copy = %q", b)
	}
	if warn, err = Prepare(dir, paths[0], paths[1], paths[2]); err != nil || warn {
		t.Fatalf("same: %v, %v", warn, err)
	}
	write(t, paths[1], []byte("changed"), 0o644)
	if warn, err = Prepare(dir, paths[0], paths[1], paths[2]); err != nil || !warn {
		t.Fatalf("changed: %v, %v", warn, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "activation.xml")); string(b) != "a" {
		t.Fatalf("copy overwritten: %q", b)
	}
}

func TestFulfill_FailureOnStdout(t *testing.T) {
	tools := Tools{Dir: "/w", Downloader: fake(t, "echo 'Message : E_ADEPT_X'; exit 1")}
	_, err := tools.Fulfill(context.Background(), "b.acsm", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "E_ADEPT_X") {
		t.Fatalf("err = %v", err)
	}
}

func TestPrepare_PartialFailureRemovesDir(t *testing.T) {
	src := t.TempDir()
	d, k := filepath.Join(src, "d"), filepath.Join(src, "k")
	write(t, d, []byte("d"), 0o644)
	write(t, k, []byte("k"), 0o644)
	dir := filepath.Join(t.TempDir(), "work")
	if _, err := Prepare(dir, d, filepath.Join(src, "missing"), k); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("dir still there: %v", err)
	}
}

func TestFulfill_FailureWithoutProgress(t *testing.T) {
	script := `i=0; while [ $i -le 100 ]; do printf 'Download %d%%' $i; [ $((i % 10)) -eq 0 ] && printf '\r'; i=$((i+1)); done
echo 'Exception code : 0x1234 E_REAL_ERROR'; exit 1`
	tools := Tools{Dir: "/w", Downloader: fake(t, script)}
	_, err := tools.Fulfill(t.Context(), "/x.acsm", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "E_REAL_ERROR") || strings.Contains(err.Error(), "Download") {
		t.Fatalf("err = %v", err)
	}
}
