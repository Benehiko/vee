package images

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/codingsince1985/checksum"
	"go.uber.org/zap"

	"github.com/Benehiko/vee/internal/utils"
	"github.com/Benehiko/vee/provider"
)

const (
	archMirrorURL = "https://geo.mirror.pkgbuild.com/iso"

	ArchLatest ArchVersion = "latest"
)

// ArchVersion is a monthly release string like "2026.07.01", or ArchLatest.
type ArchVersion string

var KnownArchVersions = []ArchVersion{ArchLatest}

var archISOName = regexp.MustCompile(`^archlinux-(\d{4}\.\d{2}\.\d{2})-x86_64\.iso$`)

type ArchImage struct {
	*BaseImage
	version ArchVersion
	mirror  string
}

func NewArchImage(p provider.Provider, version ArchVersion) *ArchImage {
	return &ArchImage{
		BaseImage: NewBaseImage(p),
		version:   version,
		mirror:    archMirrorURL,
	}
}

func (a *ArchImage) resolve(ctx context.Context) (string, error) {
	url := a.mirror + "/" + string(a.version) + "/sha256sums.txt"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := utils.DirectHTTPClientWithTimeout(30 * time.Second).Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("arch release %s is not on the mirror, which keeps only the last few months; use %q", a.version, ArchLatest)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	for line := range strings.SplitSeq(string(b), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		m := archISOName.FindStringSubmatch(fields[1])
		if m == nil || (a.version != ArchLatest && string(a.version) != m[1]) {
			continue
		}
		a.version = ArchVersion(m[1])
		return fields[0], nil
	}
	return "", fmt.Errorf("checksum not found for %s in %s", a.Name(), url)
}

func (a *ArchImage) Distro() string  { return "arch" }
func (a *ArchImage) Version() string { return string(a.version) }
func (a *ArchImage) Name() string    { return "archlinux-" + string(a.version) + "-x86_64.iso" }

func (a *ArchImage) AbsolutePath() string {
	return filepath.Join(a.basePath, a.Name())
}

func (a *ArchImage) Delete() error {
	if _, err := os.Stat(a.AbsolutePath()); os.IsNotExist(err) {
		return nil
	}
	return os.Remove(a.AbsolutePath())
}

func (a *ArchImage) checksum() (string, error) {
	return checksum.SHA256sum(a.AbsolutePath())
}

func (a *ArchImage) Download(ctx context.Context) error {
	targetChecksum, err := a.resolve(ctx)
	if err != nil {
		return err
	}
	a.provider.Logger().Info("downloading", zap.String("file", a.Name()))

	if _, err := os.Stat(a.AbsolutePath()); err == nil {
		sha256, err := a.checksum()
		if err != nil {
			return err
		}
		if sha256 == targetChecksum {
			a.provider.Logger().Info("skipping download",
				zap.String("file", a.AbsolutePath()),
				zap.String("reason", "already downloaded"))
			return nil
		}
		a.provider.Logger().Warn("removing file due to checksum mismatch",
			zap.String("file", a.AbsolutePath()),
			zap.String("expected", targetChecksum),
			zap.String("actual", sha256))
		if err := os.Remove(a.AbsolutePath()); err != nil {
			return err
		}
	}

	url := a.mirror + "/" + string(a.version) + "/" + a.Name()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}

	resp, err := utils.DirectHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}

	if err := os.MkdirAll(a.basePath, 0o750); err != nil {
		return err
	}

	f, err := os.Create(a.AbsolutePath())
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	if err := a.CreateImage(f, resp.Body, resp.ContentLength); err != nil {
		return err
	}

	sha256, err := a.checksum()
	if err != nil {
		return err
	}
	if sha256 != targetChecksum {
		a.provider.Logger().Error("checksum mismatch",
			zap.String("file", a.AbsolutePath()),
			zap.String("expected", targetChecksum),
			zap.String("actual", sha256))
		return fmt.Errorf("checksum mismatch: expected %s, got %s", targetChecksum, sha256)
	}

	return nil
}
