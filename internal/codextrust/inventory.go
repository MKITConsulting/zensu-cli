package codextrust

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

const (
	pluginID = "zensu@zensu"
	hookSpec = "hooks/hooks.json"
)

var (
	versionRE    = regexp.MustCompile("^(0|[1-9][0-9]{0,8})(\\.(0|[1-9][0-9]{0,8})){2}$")
	hashRE       = regexp.MustCompile("^sha256:[0-9a-f]{64}/sha256:[0-9a-f]{64}$")
	eventRE      = regexp.MustCompile("^[A-Z][A-Za-z]+$")
	wordBoundary = regexp.MustCompile("([a-z])([A-Z])")
)

func validVersion(s string) bool { return versionRE.MatchString(s) }

type server interface {
	Call(method string, params, result any) error
	Close()
}

type reviewer struct {
	home, cwd string
	connect   func(context.Context, string, string) (server, error)
	fetch     func(context.Context, string) (Release, error)
	previous  func(context.Context, string) (string, error)
}

// Pointers distinguish an intentionally disabled hook from an incomplete
// response. Never infer eligibility from a missing isManaged or enabled field.
type hook struct {
	Key, PluginID, Source, SourcePath string
	EventName, HandlerType, Command   string
	CurrentHash, TrustStatus          string
	Matcher                           *string
	Enabled, IsManaged                *bool
}

func (h hook) pending() bool {
	return *h.Enabled && !*h.IsManaged && h.needsReview()
}

func (h hook) needsReview() bool {
	return h.TrustStatus == "modified" || h.TrustStatus == "untrusted"
}

type userSettings struct {
	Plugins map[string]any
	Hooks   struct{ State map[string]map[string]any }
}

type inventory struct {
	root, version string
	hooks         []hook
	plugin        any
	state         map[string]map[string]any
}

type snapshot struct {
	inventory
	revision string
}

// Only compare reviewed Zensu values across the prompt. The user revision also
// changes when Codex saves unrelated projects. It guards the final write.
func (r reviewer) snapshot(s server) (snapshot, error) {
	var config struct {
		Layers []struct {
			Name    struct{ Type, File string }
			Version string
			Config  *userSettings
		}
	}
	if err := s.Call("config/read", map[string]any{"cwd": r.cwd, "includeLayers": true}, &config); err != nil {
		return snapshot{}, err
	}
	var snap snapshot
	snap.state = make(map[string]map[string]any)
	for _, layer := range config.Layers {
		if layer.Name.Type != "user" {
			continue
		}
		if snap.revision != "" || layer.Version == "" || layer.Name.File != filepath.Join(r.home, "config.toml") || layer.Config == nil {
			return snapshot{}, errors.New("cannot identify one versioned Codex user configuration")
		}
		snap.revision = layer.Version
		snap.plugin = layer.Config.Plugins[pluginID]
		for k, v := range layer.Config.Hooks.State {
			if strings.HasPrefix(k, pluginID+":") {
				snap.state[k] = v
			}
		}
	}
	if snap.revision == "" {
		return snapshot{}, errors.New("Codex did not report a user configuration")
	}
	var list struct {
		Data []struct {
			Cwd    string
			Hooks  []hook
			Errors []json.RawMessage
		}
	}
	if err := s.Call("hooks/list", map[string]any{"cwds": []string{r.cwd}}, &list); err != nil {
		return snapshot{}, err
	}
	if len(list.Data) != 1 || list.Data[0].Cwd != r.cwd || len(list.Data[0].Errors) != 0 {
		return snapshot{}, errors.New("incomplete Codex hook inventory, check /hooks")
	}
	for _, h := range list.Data[0].Hooks {
		if h.PluginID != pluginID && !strings.HasPrefix(h.Key, pluginID+":") {
			continue
		}
		if h.PluginID != pluginID || h.Source != "plugin" || !strings.HasPrefix(h.Key, pluginID+":") || h.Enabled == nil || h.IsManaged == nil || !hashRE.MatchString(h.CurrentHash) {
			return snapshot{}, errors.New("unexpected Zensu hook identity or missing content-bound hash, check /hooks")
		}
		switch h.TrustStatus {
		case "trusted", "untrusted", "modified":
		case "managed":
			if !*h.IsManaged {
				return snapshot{}, errors.New("inconsistent managed hook metadata")
			}
		default:
			return snapshot{}, errors.New("unknown Codex hook trust status")
		}
		if snap.root == "" {
			snap.version = filepath.Base(filepath.Dir(filepath.Dir(h.SourcePath)))
			if !validVersion(snap.version) {
				return snapshot{}, errors.New("unexpected Zensu plugin version")
			}
			snap.root = filepath.Join(r.home, "plugins", "cache", "zensu", "zensu", snap.version)
		}
		if h.SourcePath != filepath.Join(snap.root, hookSpec) {
			return snapshot{}, errors.New("unexpected Zensu hook location")
		}
		snap.hooks = append(snap.hooks, h)
	}
	if len(snap.hooks) == 0 {
		return snapshot{}, errors.New("no zensu@zensu hooks found, check that the plugin is installed and enabled in /plugins")
	}
	sort.Slice(snap.hooks, func(i, j int) bool { return snap.hooks[i].Key < snap.hooks[j].Key })
	return snap, nil
}

// Derive every allowed config key and command from the verified release.
// Merely having a key prefixed by the plugin ID does not establish ownership.
func (inv inventory) verify(release Release) error {
	if inv.version != release.Version {
		return errors.New("installed Zensu version changed during review")
	}
	if err := verifyFiles(inv.root, release.Files); err != nil {
		return err
	}
	var spec struct {
		Hooks map[string][]struct {
			Matcher *string
			Hooks   []struct{ Type, Command string }
		}
	}
	if err := json.Unmarshal(release.Files[hookSpec], &spec); err != nil {
		return errors.New("invalid Zensu hook manifest")
	}
	expected := make(map[string]hook)
	for event, groups := range spec.Hooks {
		if !eventRE.MatchString(event) {
			return errors.New("invalid Zensu hook event")
		}
		snake := strings.ToLower(wordBoundary.ReplaceAllString(event, "${1}_${2}"))
		for i, g := range groups {
			for j, handler := range g.Hooks {
				if handler.Type != "command" || handler.Command == "" {
					return errors.New("unsupported Zensu hook handler")
				}
				key := fmt.Sprintf("%s:%s:%s:%d:%d", pluginID, hookSpec, snake, i, j)
				cmd := strings.NewReplacer("${CLAUDE_PLUGIN_ROOT}", inv.root, "${PLUGIN_ROOT}", inv.root).Replace(handler.Command)
				expected[key] = hook{EventName: strings.ToLower(event[:1]) + event[1:], Command: cmd, Matcher: g.Matcher}
			}
		}
	}
	for _, h := range inv.hooks {
		e, ok := expected[h.Key]
		if !ok || h.EventName != e.EventName || h.Command != e.Command || !reflect.DeepEqual(h.Matcher, e.Matcher) || h.HandlerType != "command" {
			return errors.New("Zensu hook registration or command does not match the release, inspect /hooks")
		}
		delete(expected, h.Key)
	}
	if len(expected) != 0 {
		return errors.New("Codex did not report all Zensu hook registrations")
	}
	return nil
}

// Account for every installed file, including non-hook files that contribute
// to Codex's content hash. Refuse links and never execute files being reviewed.
func verifyFiles(root string, files map[string][]byte) error {
	actual, err := filepath.EvalSymlinks(root)
	if err != nil || actual != root {
		return errors.New("unexpected Zensu plugin path or symlink")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return errors.New("cannot open the installed Zensu directory")
	}
	defer dir.Close()
	dirs := map[string]bool{".": true}
	for name := range files {
		for parent := path.Dir(name); !dirs[parent]; parent = path.Dir(parent) {
			dirs[parent] = true
		}
	}
	count := 0
	mismatch := errors.New("installed Zensu files differ from the official release, check the installation before trusting hooks")
	err = fs.WalkDir(dir.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return mismatch
		}
		if d.IsDir() && dirs[name] {
			return nil
		}
		expected, ok := files[name]
		if !ok || !d.Type().IsRegular() {
			return mismatch
		}
		f, err := dir.Open(filepath.FromSlash(name))
		if err != nil {
			return mismatch
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, int64(len(expected))+1))
		if err != nil || !bytes.Equal(data, expected) {
			return mismatch
		}
		count++
		return nil
	})
	if err != nil || count != len(files) {
		return mismatch
	}
	return nil
}
