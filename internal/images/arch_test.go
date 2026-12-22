package images

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"

	"github.com/Benehiko/vee/provider"
)

type archTestProvider struct{ cfg *provider.Config }

func (p archTestProvider) Config() *provider.Config { return p.cfg }
func (p archTestProvider) Logger() *zap.Logger      { return zap.NewNop() }
func (p archTestProvider) DB() *sql.DB              { return nil }

func newArchTestImage(t *testing.T, version ArchVersion) *ArchImage {
	t.Helper()
	const iso = "iso contents"
	sums := fmt.Sprintf("%x", sha256.Sum256([]byte(iso)))
	list := sums + "  archlinux-x86_64.iso\n" +
		sums + "  archlinux-2026.12.01-x86_64.iso\n" +
		"0000  archlinux-bootstrap-2026.12.01-x86_64.tar.zst\n"
	files := map[string]string{
		"/latest/sha256sums.txt":                      list,
		"/2026.12.01/sha256sums.txt":                  list,
		"/2026.12.01/archlinux-2026.12.01-x86_64.iso": iso,
		"/2026.11.01/sha256sums.txt":                  list,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	img := NewArchImage(archTestProvider{&provider.Config{ISOCachePath: t.TempDir()}}, version)
	img.mirror = srv.URL
	return img
}

func TestArchDownload(t *testing.T) {
	for _, version := range []ArchVersion{ArchLatest, "2026.12.01"} {
		t.Run(string(version), func(t *testing.T) {
			img := newArchTestImage(t, version)
			if err := img.Download(t.Context()); err != nil {
				t.Fatal(err)
			}
			if img.Version() != "2026.12.01" {
				t.Errorf("version = %q, want the dated release", img.Version())
			}
			if got := filepath.Base(img.AbsolutePath()); got != "archlinux-2026.12.01-x86_64.iso" {
				t.Errorf("cached as %q", got)
			}
			if _, err := os.Stat(img.AbsolutePath()); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestArchDownloadRefuses(t *testing.T) {
	for version, want := range map[ArchVersion]string{
		"2026.07.01": "not on the mirror",
		"2026.11.01": "checksum not found",
	} {
		t.Run(string(version), func(t *testing.T) {
			err := newArchTestImage(t, version).Download(t.Context())
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want %q", err, want)
			}
		})
	}
}

func TestArchLatestIsNotPinned(t *testing.T) {
	img, err := NewImage(archTestProvider{&provider.Config{}}, DistroArch, "latest")
	if err != nil {
		t.Fatal(err)
	}
	if img.Version() != string(ArchLatest) {
		t.Errorf("latest is pinned to %q", img.Version())
	}
}
