package cmd

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/spf13/cobra"

	"github.com/MKITConsulting/zensu-cli/internal/codextrust"
)

func NewCodexCmd(f *Factory) *cobra.Command {
	group := &cobra.Command{Use: "codex", Short: "Review the Zensu plugin for Codex"}
	var opts codextrust.Options
	var noOpen, terminal bool
	trust := &cobra.Command{
		Use:   "trust",
		Short: "Review plugin changes and approve pending zensu@zensu hooks together",
		Long: "Compare the installed zensu@zensu plugin with official GitHub releases.\n" +
			"Review the changes and pending hooks. On the Zensu plugin page in Codex\n" +
			"Desktop, click \"Trust all\" only under Zensu's Hooks. Desktop saves the\n" +
			"approvals across projects in this profile and refreshes loaded chats.\n" +
			"The CLI checks for saved approvals for up to two minutes.\n\n" +
			"Use --diff for the patch or --no-open to print the link without waiting.\n" +
			"Use --terminal without Desktop. Over SSH or on headless Linux this is\n" +
			"the default. Inspect files by number or type diff, then type trust once\n" +
			"to approve or press Enter to cancel. Redirected input or output is preview only.\n\n" +
			"Requires Codex on PATH and access to public GitHub releases. No Zensu login,\n" +
			"Git checkout or background service is required.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.OpenURL = desktopOpener(noOpen || terminal)
			opts.Terminal = terminal || (!noOpen && opts.OpenURL == nil)
			return codextrust.Run(cmd.Context(), opts, cmd.InOrStdin(), f.Out)
		},
	}
	trust.Flags().BoolVar(&opts.Preview, "preview", false, "show changes and hook status without prompting or writing")
	trust.Flags().BoolVar(&opts.JSON, "json", false, "output a JSON preview without prompting or writing")
	trust.Flags().BoolVar(&opts.Diff, "diff", false, "show the full plugin patch before the decision")
	trust.Flags().BoolVar(&noOpen, "no-open", false, "print the Zensu plugin link without launching Desktop or waiting")
	trust.Flags().BoolVar(&terminal, "terminal", false, "review and confirm in the terminal without opening Desktop")
	trust.MarkFlagsMutuallyExclusive("no-open", "terminal")
	trust.Flags().StringVar(&opts.From, "from", "", "compare with an older release X.Y.Z (default: previous immutable release)")
	group.AddCommand(trust)
	return group
}

// An SSH terminal may be interactive even though Desktop is on another machine.
func desktopOpener(noOpen bool) func(string) error {
	if noOpen || os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_CLIENT") != "" || os.Getenv("SSH_TTY") != "" {
		return nil
	}
	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return nil
	}
	if runtime.GOOS == "darwin" {
		// Let macOS accept the URL before a short-lived terminal exits.
		// Without -W, open returns while Desktop stays running.
		return func(link string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, "open", link).Run()
		}
	}
	return openBrowser
}
