package codextrust

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Desktop routes local plugins by name and marketplace file. Ask the same
// Codex profile that verified the hooks, even when its shared server is absent.
// Discovery is optional and cannot change the outcome of an approval.
func (r reviewer) desktopLink(ctx context.Context, version string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s, err := r.connect(ctx, r.home, r.cwd)
	if err != nil {
		return ""
	}
	defer s.Close()

	var list struct {
		Marketplaces []struct {
			Name, Path string
			Plugins    []struct {
				ID, Name, LocalVersion string
				Installed, Enabled     bool
			}
		}
	}
	params := map[string]any{"cwds": []string{r.cwd}, "marketplaceKinds": []string{"local"}}
	if s.Call("plugin/list", params, &list) != nil {
		return ""
	}

	var path string
	var file os.FileInfo
	for _, m := range list.Marketplaces {
		if m.Name != "zensu" {
			continue
		}
		for _, p := range m.Plugins {
			if p.ID != pluginID || p.Name != "zensu" || !p.Installed || !p.Enabled || p.LocalVersion != version {
				continue
			}
			// Desktop accepts absolute local paths, including Windows drive paths.
			if !filepath.IsAbs(m.Path) || strings.HasPrefix(filepath.ToSlash(m.Path), "//") || filepath.Base(m.Path) != "marketplace.json" {
				return ""
			}
			info, err := os.Stat(m.Path)
			if err != nil || !info.Mode().IsRegular() {
				return ""
			}
			if file != nil && !os.SameFile(file, info) {
				return "" // Multiple installations are ambiguous.
			}
			path, file = m.Path, info
		}
	}
	if path == "" {
		return ""
	}
	return "codex://plugins/zensu?marketplacePath=" + url.QueryEscape(path)
}
