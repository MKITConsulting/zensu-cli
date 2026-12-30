// Package codextrust reviews a Zensu release without running any code from it.
package codextrust

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"golang.org/x/term"
)

type Options struct {
	From                          string
	Preview, Diff, JSON, Terminal bool
	// A nil opener in Desktop mode prints the checked link without launching it.
	OpenURL func(string) error
}

func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

// Run requires a real input and output terminal for approval. The command has
// no noninteractive approval flag and never accepts a hash from the caller.
func Run(ctx context.Context, opt Options, in io.Reader, out io.Writer) error {
	if opt.From != "" && !validVersion(opt.From) {
		return errors.New("--from requires a version in X.Y.Z format")
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return errors.New("cannot determine the Codex home")
		}
		home = filepath.Join(user, ".codex")
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return err
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return errors.New("cannot locate the Codex home, install zensu@zensu in Codex first")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return err
	}
	opt.Preview = opt.Preview || !isTerminal(in) || !isTerminal(out)
	r := reviewer{home: home, cwd: cwd, connect: openServer, fetch: fetchRelease, previous: previousVersion}
	return r.review(ctx, opt, in, out)
}

func (r reviewer) read(ctx context.Context) (snapshot, error) {
	s, err := r.connect(ctx, r.home, r.cwd)
	if err != nil {
		return snapshot{}, err
	}
	defer s.Close()
	return r.snapshot(s)
}

func (r reviewer) review(ctx context.Context, opt Options, in io.Reader, out io.Writer) error {
	before, err := r.read(ctx)
	if err != nil {
		return err
	}
	base := opt.From
	if base != "" && (!validVersion(base) || !versionLess(base, before.version)) {
		return errors.New("--from must select a release older than the installed Zensu plugin")
	}
	if !opt.JSON {
		if _, err := fmt.Fprintf(out, "Checking %s v%s against its official GitHub release...\n", pluginID, before.version); err != nil {
			return err
		}
	}
	release, err := r.fetch(ctx, before.version)
	if err != nil {
		return err
	}
	if err := before.verify(release); err != nil {
		return err
	}
	if base == "" {
		base, err = r.previous(ctx, before.version)
		if err != nil {
			return err
		}
	}
	var prior Release
	if base != "" {
		prior, err = r.fetch(ctx, base)
		if err != nil {
			return err
		}
	}
	selected := before.pendingHooks()
	approved, err := before.prompt(opt, in, out, prior, release, len(selected))
	if err != nil || opt.JSON || opt.Preview {
		return err
	}
	if len(selected) == 0 {
		// A terminal retry can refresh a daemon after an earlier disconnect.
		if opt.Terminal {
			for _, h := range before.hooks {
				if *h.Enabled && !*h.IsManaged && h.TrustStatus == "trusted" {
					return r.refresh(ctx, before, out)
				}
			}
		}
		return nil
	}
	if !opt.Terminal {
		return r.desktop(ctx, before.inventory, release, out, opt.OpenURL)
	}
	if !approved {
		return nil
	}
	if err := r.commit(ctx, before.inventory, release, selected); err != nil {
		return err
	}

	// Verification uses a third, fresh process to check what a new session sees.
	after, err := r.read(ctx)
	if err != nil || after.verify(release) != nil || !before.confirmed(after.inventory) {
		return errors.New("Codex accepted the update but verification failed. Inspect /hooks before retrying")
	}
	_, err = fmt.Fprintf(out, "Verified %d new Zensu approvals in a fresh Codex process.\n", len(selected))
	if err != nil {
		return err
	}
	return r.refresh(ctx, after, out)
}

func (inv inventory) pendingHooks() []hook {
	var pending []hook
	for _, h := range inv.hooks {
		if h.pending() {
			pending = append(pending, h)
		}
	}
	return pending
}

func (inv inventory) prompt(opt Options, in io.Reader, out io.Writer, prior, release Release, pending int) (bool, error) {
	changes := changesBetween(prior.Files, release.Files)
	type summary struct {
		Event   string `json:"event"`
		Command string `json:"command"`
		Status  string `json:"status"`
	}
	hooks := make([]summary, 0, len(inv.hooks))
	for _, h := range inv.hooks {
		status := h.TrustStatus
		if *h.IsManaged {
			status = "managed"
		} else if !*h.Enabled {
			status = "disabled"
		}
		cmd := strings.ReplaceAll(h.Command, inv.root, "$PLUGIN_ROOT")
		hooks = append(hooks, summary{h.EventName, safe(cmd), status})
	}
	patch := func(w io.Writer, c change) error { return writePatch(w, c, prior.Files[c.Path], release.Files[c.Path]) }
	all := func(w io.Writer) error {
		for _, c := range changes {
			if err := patch(w, c); err != nil {
				return err
			}
		}
		return nil
	}

	// Machine-readable output is always a preview, even on an interactive TTY.
	if opt.JSON {
		report := map[string]any{
			"plugin": pluginID, "version": inv.version, "from": prior.Version,
			"preview": true, "changes": changes, "hooks": hooks, "pending": pending,
		}
		if opt.Diff {
			var diff strings.Builder
			if err := all(&diff); err != nil {
				return false, err
			}
			report["diff"] = diff.String()
		}
		return false, json.NewEncoder(out).Encode(report)
	}
	w := bufio.NewWriter(out)
	if prior.Version == "" {
		fmt.Fprintln(w, "No earlier immutable release found. Showing the full plugin.")
	} else {
		label := "previous release, use --from X.Y.Z if you skipped versions"
		if opt.From != "" {
			label = "selected comparison"
		}
		fmt.Fprintf(w, "Comparing v%s (%s) with installed v%s.\n", prior.Version, label, inv.version)
	}
	fmt.Fprintf(w, "\n%d changed files\n", len(changes))
	for i, c := range changes {
		fmt.Fprintf(w, "%3d  %-9s %s\n", i+1, c.Status, safe(c.Path))
	}
	if opt.Diff {
		if err := all(w); err != nil {
			return false, err
		}
	}
	fmt.Fprintf(w, "\n%d of %d Zensu hooks need approval\n", pending, len(inv.hooks))
	for _, h := range hooks {
		fmt.Fprintf(w, "  %-10s %-17s %s\n", h.Status, h.Event, h.Command)
	}
	if pending == 0 || opt.Preview {
		if pending == 0 {
			fmt.Fprintln(w, "No pending enabled Zensu hooks. No approvals changed.")
		} else {
			fmt.Fprintln(w, "Preview only. No approvals written.")
		}
		return false, w.Flush()
	}
	fmt.Fprintln(w, "\nHooks can run outside the sandbox. Approval applies across projects in this Codex home.")
	if !opt.Terminal {
		if !opt.Diff {
			fmt.Fprintln(w, "For a full patch before deciding, run zensu codex trust --preview --diff.")
		}
		return false, w.Flush()
	}
	reader := bufio.NewReader(in)
	for {
		fmt.Fprintln(w, "Enter a file number to inspect it, diff for all changes, or press Enter to cancel.")
		fmt.Fprintf(w, "Type trust to approve %d pending hooks for %s v%s: ", pending, pluginID, inv.version)
		if err := w.Flush(); err != nil {
			return false, err
		}
		line, err := reader.ReadSlice('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return false, errors.New("could not read confirmation. No approvals written")
		}
		answer := strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r")
		if err == nil && answer == "trust" {
			return true, nil
		}
		n, parseErr := strconv.Atoi(answer)
		switch {
		case err == nil && answer == "diff":
			if e := all(w); e != nil {
				return false, e
			}
		case err == nil && parseErr == nil && n > 0 && n <= len(changes):
			if e := patch(w, changes[n-1]); e != nil {
				return false, e
			}
		default:
			_, err = fmt.Fprintln(out, "Cancelled. No approvals written.")
			return false, err
		}
	}
}

func (r reviewer) recheck(s server, reviewed inventory, release Release) (snapshot, error) {
	current, err := r.snapshot(s)
	if err != nil {
		return snapshot{}, err
	}
	if !reflect.DeepEqual(reviewed, current.inventory) || current.verify(release) != nil {
		return snapshot{}, errors.New("Zensu installation, selection or permissions changed. No approvals written. Run zensu codex trust again")
	}
	return current, nil
}

func (r reviewer) commit(ctx context.Context, reviewed inventory, release Release, selected []hook) error {
	s, err := r.connect(ctx, r.home, r.cwd)
	if err != nil {
		return err
	}
	defer s.Close()
	current, err := r.recheck(s, reviewed, release)
	if err != nil {
		return err
	}
	// Keys and opaque hashes come only from the original, verified inventory.
	// Do not retry a conflicting write against a newer configuration.
	edits := make([]map[string]string, 0, len(selected))
	for _, h := range selected {
		edits = append(edits, map[string]string{"keyPath": "hooks.state.\"" + h.Key + "\".trusted_hash", "mergeStrategy": "upsert", "value": h.CurrentHash})
	}
	params := map[string]any{"edits": edits, "expectedVersion": current.revision, "reloadUserConfig": true}
	var result struct{ Status, FilePath string }
	if err := s.Call("config/batchWrite", params, &result); err != nil || result.Status != "ok" || result.FilePath != filepath.Join(r.home, "config.toml") {
		return errors.New("Codex did not confirm the write. Run zensu codex trust --preview before retrying")
	}
	return nil
}

func (inv inventory) confirmed(after inventory) bool {
	if len(inv.hooks) != len(after.hooks) {
		return false
	}
	for i, want := range inv.hooks {
		if want.pending() {
			want.TrustStatus = "trusted"
			saved := after.state[want.Key]
			declaration, content, _ := strings.Cut(want.CurrentHash, "/")
			if saved["trusted_hash"] != declaration || saved["trusted_content_hash"] != content {
				return false
			}
		}
		if !reflect.DeepEqual(want, after.hooks[i]) {
			return false
		}
	}
	return true
}
