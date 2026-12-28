package codextrust

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (fn releaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func releaseResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func releaseArchive(t *testing.T, extra string, mode fs.FileMode) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name, contents string, mode fs.FileMode) {
		h := &zip.FileHeader{Name: name}
		h.SetMode(mode)
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, contents); err != nil {
			t.Fatal(err)
		}
	}
	add("README.md", "outer", 0644)
	add("plugins/zensu/", "", fs.ModeDir|0755)
	add("plugins/zensu/README.md", "inside", 0644)
	add("plugins/zensu/.codex-plugin/plugin.json", `{"name":"zensu","version":"1.2.3"}`, 0644)
	if extra != "" {
		add(extra, "extra", mode)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestOfficialReleaseDownload(t *testing.T) {
	archive := releaseArchive(t, "", 0)
	metadata := fmt.Sprintf(`{"tag_name":"v1.2.3","immutable":true,"assets":[{"name":"zensu-codex-v1.2.3.zip","state":"uploaded","size":%d,"digest":"sha256:%x","browser_download_url":"https://never.example.net/evil"}]}`, len(archive), sha256.Sum256(archive))
	okURL := "https://release-assets.githubusercontent.com/asset?signature=private"
	for _, tc := range []struct{ name, meta, redirect string }{
		{"valid", metadata, okURL},
		{"wrong tag", strings.Replace(metadata, "v1.2.3", "v1.2.2", 1), okURL},
		{"wrong asset", strings.Replace(metadata, ".zip", ".tar", 1), okURL},
		{"draft", strings.Replace(metadata, "{", `{"draft":true,`, 1), okURL},
		{"prerelease", strings.Replace(metadata, "{", `{"prerelease":true,`, 1), okURL},
		{"mutable", strings.Replace(metadata, "true", "false", 1), okURL},
		{"digest", strings.Replace(metadata, "sha256:", "sha256:0", 1), okURL},
		{"foreign host", metadata, "https://evil.example.net/?private"},
		{"user info", metadata, "https://private@release-assets.githubusercontent.com/asset"},
		{"http", metadata, strings.Replace(okURL, "https:", "http:", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := githubReleases{transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
				if req.Method != http.MethodGet || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
					t.Fatal("unexpected request credentials or method")
				}
				switch req.URL.String() {
				case "https://api.github.com/repos/MKITConsulting/zensu-codex/releases/tags/v1.2.3":
					return releaseResponse(200, tc.meta), nil
				case "https://github.com/MKITConsulting/zensu-codex/releases/download/v1.2.3/zensu-codex-v1.2.3.zip":
					res := releaseResponse(302, "")
					res.Header.Set("Location", tc.redirect)
					return res, nil
				case okURL:
					return releaseResponse(200, string(archive)), nil
				default:
					t.Fatalf("unexpected release URL %s", req.URL)
					return nil, nil
				}
			})}
			got, err := source.fetch(context.Background(), "1.2.3")
			if tc.name == "valid" {
				if err != nil || got.Version != "1.2.3" || len(got.Files) != 2 || string(got.Files["README.md"]) != "inside" {
					t.Fatalf("release mismatch: %v (%v)", got, err)
				}
			} else if err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("wanted safe rejection, got %v", err)
			}
		})
	}
}

func TestUnsafePluginArchive(t *testing.T) {
	for _, tc := range []struct {
		entry string
		mode  fs.FileMode
	}{
		{"plugins/zensu/README.md", 0644},
		{"plugins/zensu/../escape", 0644},
		{"plugins/zensu/C:/escape", 0644},
		{"plugins/zensu/hidden\\file", 0644},
		{"plugins/zensu/link", fs.ModeSymlink | 0777},
		{"/absolute", 0644},
	} {
		if _, err := pluginFiles(releaseArchive(t, tc.entry, tc.mode), "1.2.3"); err == nil {
			t.Errorf("accepted unsafe entry %q", tc.entry)
		}
	}
	if _, err := pluginFiles(releaseArchive(t, "", 0), "1.2.4"); err == nil {
		t.Error("accepted another version's manifest")
	}
}

func TestPreviousImmutableRelease(t *testing.T) {
	metadata := `[{"tag_name":"v1.10.0","immutable":true},{"tag_name":"v1.9.9","immutable":true},
		{"tag_name":"v2.0.0","immutable":true},{"tag_name":"v1.10.2","immutable":false},
		{"tag_name":"v1.10.3","immutable":true,"prerelease":true},
		{"tag_name":"v1.10.4","immutable":true,"draft":true},
		{"tag_name":"v1.10.5-rc","immutable":true}]`
	source := githubReleases{transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "api.github.com" || req.URL.Path != "/repos/MKITConsulting/zensu-codex/releases" {
			t.Fatal("unexpected release history request")
		}
		return releaseResponse(200, metadata), nil
	})}
	for version, want := range map[string]string{"1.10.5": "1.10.0", "1.10.0": "1.9.9", "1.9.9": ""} {
		if got, err := source.previous(context.Background(), version); err != nil || got != want {
			t.Errorf("previous(%q) = %q, %v; want %q", version, got, err, want)
		}
	}
}

func TestReleaseRequestLimits(t *testing.T) {
	calls := 0
	source := githubReleases{transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		return releaseResponse(http.StatusOK, "oversized"), nil
	})}
	if _, err := source.fetch(context.Background(), "../1.2.3"); err == nil || calls != 0 {
		t.Fatal("invalid version must fail before the first request")
	}
	if _, err := source.get(context.Background(), releaseAPI, 8); err == nil {
		t.Fatal("accepted oversized response")
	}
}

func TestReleaseHistoryPagination(t *testing.T) {
	pageOne := "[" + strings.Repeat(`{"tag_name":"v2.0.0","immutable":true},`, 99) +
		`{"tag_name":"v1.1.0","immutable":true}]`
	source := githubReleases{transport: releaseTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Query().Get("page") {
		case "1":
			return releaseResponse(http.StatusOK, pageOne), nil
		case "2":
			return releaseResponse(http.StatusOK, `[{"tag_name":"v1.2.0","immutable":true}]`), nil
		default:
			t.Fatal("unexpected release page")
			return nil, nil
		}
	})}
	if got, err := source.previous(context.Background(), "1.3.0"); err != nil || got != "1.2.0" {
		t.Fatalf("expected newest eligible release from page 2, got %q (%v)", got, err)
	}
}
