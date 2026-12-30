package codextrust

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type pluginSummary struct {
	ID, Name, LocalVersion string
	Installed, Enabled     bool
}

func (p pluginSummary) matches(version string) bool {
	return p.ID == pluginID && p.Name == "zensu" && p.Installed && p.Enabled && p.LocalVersion == version
}

// Use the same profile and the same plugin detail keys that Desktop uses for
// its per-plugin Trust all button. The marketplace alone does not establish scope.
func (r reviewer) desktopLink(ctx context.Context, reviewed inventory, release Release) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	s, err := r.connect(ctx, r.home, r.cwd)
	if err != nil {
		return "", err
	}
	defer s.Close()
	path := r.marketplacePath(s, reviewed.version)
	if path == "" {
		return "", errors.New("cannot identify a unique local Zensu marketplace. Check your Codex profile or use zensu codex trust --terminal")
	}
	if !reviewed.matchesDetail(s, path) {
		return "", errors.New("cannot verify the Zensu plugin page and its hooks. Check your Codex version or use zensu codex trust --terminal")
	}
	if _, err := r.recheck(s, reviewed, release); err != nil {
		return "", err
	}
	return "codex://plugins/zensu?marketplacePath=" + url.QueryEscape(path), nil
}

func (inv inventory) matchesDetail(s server, path string) bool {
	var detail struct {
		Plugin struct {
			MarketplaceName, MarketplacePath string
			Summary                          pluginSummary
			Hooks                            []struct{ Key, EventName string }
		}
	}
	params := map[string]string{"marketplacePath": path, "pluginName": "zensu"}
	if s.Call("plugin/read", params, &detail) != nil {
		return false
	}
	p := detail.Plugin
	if p.MarketplaceName != "zensu" || p.MarketplacePath != path || !p.Summary.matches(inv.version) || len(p.Hooks) != len(inv.hooks) {
		return false
	}
	events := make(map[string]string, len(inv.hooks))
	for _, h := range inv.hooks {
		events[h.Key] = h.EventName
	}
	for _, h := range p.Hooks {
		if event, ok := events[h.Key]; !ok || event != h.EventName {
			return false
		}
		delete(events, h.Key)
	}
	return len(events) == 0
}

func (r reviewer) marketplacePath(s server, version string) string {
	var list struct {
		Marketplaces []struct {
			Name, Path string
			Plugins    []pluginSummary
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
			if !p.matches(version) {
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
	return path
}
