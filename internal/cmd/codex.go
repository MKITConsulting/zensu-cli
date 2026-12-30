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
	var noOpen bool
	trust := &cobra.Command{
		Use:   "trust",
		Short: "Review plugin changes and approve pending zensu@zensu hooks together",
		Long: "Compare the installed zensu@zensu plugin with official GitHub releases.\n" +
			"Inspect files by number or type diff to see the full patch. Type trust once\n" +
			"to approve the listed pending enabled Zensu hooks across projects in this\n" +
			"Codex home. Press Enter to cancel. Redirected input or output is preview only.\n\n" +
			"After verification, the CLI checks for loaded chats on the shared Codex\n" +
			"server and reloads it if needed. It finds Zensu's marketplace.json in the\n" +
			"active Codex profile. If no chats are loaded or the reload is unconfirmed,\n" +
			"it tries to open the plugin page so you can turn Zensu off and back on.\n" +
			"Use --no-open to print the link without opening Desktop.\n\n" +
			"Requires Codex on PATH and access to public GitHub releases. No Zensu login,\n" +
			"Git checkout or background service is required.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts.OpenURL = desktopOpener(noOpen)
			return codextrust.Run(cmd.Context(), opts, cmd.InOrStdin(), f.Out)
		},
	}
	trust.Flags().BoolVar(&opts.Preview, "preview", false, "show changes and hook status without prompting or writing")
	trust.Flags().BoolVar(&opts.JSON, "json", false, "output a JSON preview without prompting or writing")
	trust.Flags().BoolVar(&opts.Diff, "diff", false, "show the full plugin patch before the decision")
	trust.Flags().BoolVar(&noOpen, "no-open", false, "print the Zensu plugin link without launching Desktop")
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
