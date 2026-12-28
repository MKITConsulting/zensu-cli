package cmd

import (
	"github.com/spf13/cobra"

	"github.com/MKITConsulting/zensu-cli/internal/codextrust"
)

func NewCodexCmd(f *Factory) *cobra.Command {
	group := &cobra.Command{Use: "codex", Short: "Review the Zensu plugin for Codex"}
	var opts codextrust.Options
	trust := &cobra.Command{
		Use:   "trust",
		Short: "Review plugin changes and approve pending zensu@zensu hooks together",
		Long: "Compare the installed zensu@zensu plugin with official GitHub releases.\n" +
			"Inspect files by number or type diff to see the full patch. Type trust once\n" +
			"to approve the listed pending enabled Zensu hooks across projects in this\n" +
			"Codex home. Press Enter to cancel. Redirected input or output is preview only.\n\n" +
			"Requires Codex on PATH and access to public GitHub releases. No Zensu login,\n" +
			"Git checkout or background service is required.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return codextrust.Run(cmd.Context(), opts, cmd.InOrStdin(), f.Out)
		},
	}
	trust.Flags().BoolVar(&opts.Preview, "preview", false, "show changes and hook status without prompting or writing")
	trust.Flags().BoolVar(&opts.JSON, "json", false, "output a JSON preview without prompting or writing")
	trust.Flags().BoolVar(&opts.Diff, "diff", false, "show the full plugin patch before the decision")
	trust.Flags().StringVar(&opts.From, "from", "", "compare with an older release X.Y.Z (default: previous immutable release)")
	group.AddCommand(trust)
	return group
}
