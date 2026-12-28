package codextrust

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/MKITConsulting/zensu-cli/internal/update"
)

const (
	releaseRepo = "MKITConsulting/zensu-codex"
	releaseAPI  = "https://api.github.com/repos/" + releaseRepo + "/releases"
	maxMetadata = 4 << 20
	maxZIP      = 16 << 20
	maxExpanded = 32 << 20
)

type Release struct {
	Version string
	Files   map[string][]byte
}

type githubReleases struct{ transport http.RoundTripper }

type releaseInfo struct {
	Tag                          string `json:"tag_name"`
	Draft, Prerelease, Immutable bool
	Assets                       []struct {
		Name, State, Digest string
		Size                int64
	}
}

func versionLess(a, b string) bool { return update.IsNewer(b, a) }

func previousVersion(ctx context.Context, version string) (string, error) {
	return githubReleases{}.previous(ctx, version)
}

func fetchRelease(ctx context.Context, version string) (Release, error) {
	return githubReleases{}.fetch(ctx, version)
}

// The release feed is chronological, not semver-sorted. Never infer the
// comparison version from feed position or follow an arbitrary pagination URL.
func (g githubReleases) previous(ctx context.Context, version string) (string, error) {
	if !validVersion(version) {
		return "", errors.New("invalid Zensu plugin version")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	best := ""
	for page := 1; page <= 10; page++ {
		body, err := g.get(ctx, fmt.Sprintf("%s?per_page=100&page=%d", releaseAPI, page), maxMetadata)
		if err != nil {
			return "", err
		}
		var releases []releaseInfo
		if json.Unmarshal(body, &releases) != nil || releases == nil {
			return "", errors.New("invalid GitHub release list")
		}
		for _, r := range releases {
			v, ok := strings.CutPrefix(r.Tag, "v")
			if ok && r.Immutable && !r.Draft && !r.Prerelease && validVersion(v) && versionLess(v, version) && (best == "" || versionLess(best, v)) {
				best = v
			}
		}
		if len(releases) < 100 {
			return best, nil
		}
	}
	return "", errors.New("release history too large, specify the comparison release with --from")
}

func (g githubReleases) fetch(ctx context.Context, version string) (Release, error) {
	if !validVersion(version) {
		return Release{}, errors.New("invalid Zensu plugin version")
	}
	tag := "v" + version
	body, err := g.get(ctx, releaseAPI+"/tags/"+tag, maxMetadata)
	if err != nil {
		return Release{}, err
	}
	var r releaseInfo
	if json.Unmarshal(body, &r) != nil || r.Tag != tag || !r.Immutable || r.Draft || r.Prerelease || len(r.Assets) != 1 {
		return Release{}, fmt.Errorf("could not verify the immutable Zensu release %s", tag)
	}
	asset := r.Assets[0]
	name := "zensu-codex-" + tag + ".zip"
	if asset.Name != name || asset.State != "uploaded" || asset.Size <= 0 || asset.Size > maxZIP || !strings.HasPrefix(asset.Digest, "sha256:") {
		return Release{}, fmt.Errorf("invalid Zensu release asset for %s", tag)
	}
	// Never accept a download URL from plugin files or remote metadata.
	archive, err := g.get(ctx, "https://github.com/"+releaseRepo+"/releases/download/"+tag+"/"+name, asset.Size)
	if err != nil {
		return Release{}, err
	}
	if int64(len(archive)) != asset.Size || fmt.Sprintf("sha256:%x", sha256.Sum256(archive)) != asset.Digest {
		return Release{}, fmt.Errorf("Zensu release checksum mismatch for %s", tag)
	}
	files, err := pluginFiles(archive, version)
	if err != nil {
		return Release{}, err
	}
	return Release{Version: version, Files: files}, nil
}

func (g githubReleases) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "zensu-cli/codex-trust")
	client := http.Client{Transport: g.transport, Timeout: 30 * time.Second, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		u := next.URL
		if len(via) == 1 && via[0].URL.Host == "github.com" && u.Scheme == "https" && u.User == nil &&
			(u.Host == "release-assets.githubusercontent.com" || u.Host == "objects.githubusercontent.com") {
			return nil
		}
		return http.ErrUseLastResponse
	}}
	res, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// URL errors can contain a signed asset URL.
		return nil, errors.New("cannot reach the official Zensu GitHub releases")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub release request failed (HTTP %d)", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("incomplete or oversized GitHub release response")
	}
	return data, nil
}

// Compare only the packaged plugin. Never unpack the archive on disk.
func pluginFiles(archive []byte, version string) (map[string][]byte, error) {
	z, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil || len(z.File) > 4096 {
		return nil, errors.New("invalid Zensu release archive")
	}
	files := make(map[string][]byte)
	seen := make(map[string]bool)
	remaining := uint64(maxExpanded)
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		if len(name) > 1024 || name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 || seen[name] {
			return nil, errors.New("unsafe or duplicate Zensu release path")
		}
		seen[name] = true
		if f.Mode().Type() == fs.ModeDir && f.UncompressedSize64 == 0 {
			continue
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 > remaining {
			return nil, errors.New("unsupported or oversized Zensu release entry")
		}
		remaining -= f.UncompressedSize64
		rel, ok := strings.CutPrefix(name, "plugins/zensu/")
		if !ok {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, errors.New("unreadable Zensu release entry")
		}
		data, err := io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
		r.Close()
		if err != nil || uint64(len(data)) != f.UncompressedSize64 {
			return nil, errors.New("invalid Zensu release contents")
		}
		files[rel] = data
	}
	var manifest struct{ Name, Version string }
	if json.Unmarshal(files[".codex-plugin/plugin.json"], &manifest) != nil || manifest.Name != "zensu" || manifest.Version != version {
		return nil, errors.New("Zensu release manifest does not match the requested version")
	}
	return files, nil
}
