package codextrust

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"
)

// Only Desktop writes approvals here. Its plugin page selects every modified
// or untrusted hook of the plugin, even if the user disabled a hook.
func (r reviewer) desktop(ctx context.Context, reviewed inventory, release Release, out io.Writer, openURL func(string) error) error {
	for _, h := range reviewed.hooks {
		if h.needsReview() && !h.pending() {
			return errors.New("Desktop could also trust disabled or managed Zensu hooks. Run zensu codex trust --terminal to approve only the listed eligible hooks")
		}
	}
	link, err := r.desktopLink(ctx, reviewed, release)
	if err != nil {
		return err
	}
	// Record the initial state before even printing a clickable link.
	var before os.FileInfo
	if openURL != nil {
		before, err = os.Stat(filepath.Join(r.home, "config.toml"))
		if err != nil {
			return errors.New("cannot monitor the Codex profile. Run zensu codex trust --preview to check its status")
		}
	}
	count := len(reviewed.pendingHooks())
	if _, err := fmt.Fprintf(out, "\nCodex Desktop · %s v%s\n%s\n"+
		"Review the changes above. On the Zensu plugin page, check that Hooks shows %d pending.\n"+
		"Click \"Trust all\" only in that Zensu section. Skip the global approval in chat.\n"+
		"If the version or count differs, close the page and review again.\n", pluginID, reviewed.version, link, count); err != nil {
		return err
	}
	if openURL == nil {
		_, err := fmt.Fprintln(out, "Open the link in the same Codex profile. Check the result with zensu codex trust --preview.")
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := openURL(link); err != nil {
		return errors.New("could not launch Codex Desktop. Use the link above or run zensu codex trust --terminal")
	}
	if _, err := fmt.Fprintln(out, "Waiting up to 2 minutes for Codex to save your choice. Ctrl+C stops the check.\nIf Desktop does not open, use zensu codex trust --terminal."); err != nil {
		return err
	}
	if err := r.waitForApproval(ctx, before, reviewed, release); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Verified %d new Zensu approvals in a fresh Codex process. Registered Desktop chats can pick up the new context on your next message.\n", count)
	return err
}

// File metadata is just a wakeup signal. Only a fresh Codex inventory, both
// saved hashes and the exact reviewed release can confirm the approval.
func (r reviewer) waitForApproval(ctx context.Context, before os.FileInfo, reviewed inventory, release Release) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("Desktop approval not confirmed (%w). Check zensu codex trust --preview", ctx.Err())
		case <-tick.C:
		}
		info, err := os.Stat(filepath.Join(r.home, "config.toml"))
		if err != nil || (os.SameFile(info, before) && info.ModTime().Equal(before.ModTime()) && info.Size() == before.Size()) {
			continue
		}
		before = info
		current, err := r.read(ctx)
		if err != nil || current.verify(release) != nil || !reflect.DeepEqual(reviewed.plugin, current.plugin) {
			return errors.New("could not verify the reviewed Zensu installation. Check zensu codex trust --preview")
		}
		if reviewed.confirmed(current.inventory) {
			return nil
		}
		if !reflect.DeepEqual(reviewed, current.inventory) {
			return errors.New("Zensu hooks or approvals changed during review. Check zensu codex trust --preview")
		}
	}
}
