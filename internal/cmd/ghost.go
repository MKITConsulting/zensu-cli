package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

const legacyGhostCandidateLimit = 200

const legacyGhostScanRefusal = "at least one candidate is required"

const ghostDependenciesBackend = "Zensu backend v0.136.0 or later"

const ghostDependenciesUnknown = "this server does not know the dependencies of a ghost scan"

const ghostComparisonBackend = "a Zensu backend newer than v0.137.0"

const ghostScanChanged = "scan_changed"

const absentGhostCandidate = "00000000-0000-0000-0000-000000000000"

const ghostWarningsHelp = "each warning is printed as a \"warning: <message>\" line on stderr after the summary, and --json keeps them in the response's warnings array."

func NewGhostCmd(f *Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ghost",
		Short: "Manage Ghost scans, feature candidates and detected dependencies",
	}
	cmd.AddCommand(
		newGhostScanCmd(f),
		newGhostCandidatesCmd(f),
		newGhostDependenciesCmd(f),
		newGhostApproveCmd(f),
		newGhostRejectCmd(f),
		newGhostBatchCmd(f),
		newGhostApplyCmd(f),
	)
	return cmd
}

func ghostScanPath(product, scan string) string {
	return "/api/products/" + product + "/ghost/scans/" + scan
}

func requireGhostScanIDs(product, scan string) error {
	if err := requireUUIDFlag("product", product); err != nil {
		return err
	}
	if !uuidFlagPattern.MatchString(scan) {
		return fmt.Errorf("the scan id must be a UUID, got %q", sanitizeTerminal(scan))
	}
	return nil
}

func ghostScanError(err error, dependencies int) error {
	e, ok := apiErrorOf(err)
	if !ok || dependencies == 0 || e.status != http.StatusBadRequest || e.plain != legacyGhostScanRefusal {
		return err
	}
	return &codedError{code: codeUnsupported, message: "this server takes no ghost scan without candidates, so nothing was stored; a scan of dependencies alone needs " + ghostDependenciesBackend}
}

func ghostDependencyRouteError(ctx context.Context, f *Factory, scanPath string, err error) error {
	e, ok := apiErrorOf(err)
	if !ok || e.status != http.StatusNotFound || e.code != "" {
		return err
	}
	if _, probeErr := f.request(ctx, http.MethodGet, scanPath, nil); probeErr != nil {
		return err
	}
	return &codedError{code: codeUnsupported, message: ghostDependenciesUnknown + "; they need " + ghostDependenciesBackend}
}

func newGhostScanCmd(f *Factory) *cobra.Command {
	var product, candidates, components, dependencies, repoURL, branch, source string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Create a Ghost scan with discovered feature candidates and dependencies",
		Long: "Create a Ghost scan with feature candidates discovered from repository analysis (optionally deepened by a multi-perspective fan-out of read-only analysis lenses to raise recall). Candidates are created in 'pending' review status for user approval. Populate detectedSourceFiles, detectedTestFiles, and detectedDocFiles per candidate - tests and docs are first-class scan data, linked on apply. " +
			"A scan can also report the dependencies between features that the analysis found, next to the candidates or alone; they are pending too until they are reviewed. " +
			"Schema: --candidates " +
			`[{"slug":"...","title":"...","description":"...","componentSlug":"<component-slug>","confidenceScore":<0-1>,"detectedTestFiles":["<path>"],"detectedSourceFiles":["<path>"],"detectedDocFiles":["<path>"],"priority":"critical|high|medium|low","estimatedEffort":"S|M|L|XL","securityClassification":"public|internal|confidential|restricted","sourceFileAnalyses":[...]}]` +
			", --components " +
			`[{"slug":"...","name":"...","description":"..."}]` +
			", --dependencies " +
			`[{"dependentSlug":"<slug>","prerequisiteSlug":"<slug>","kind":"requires|uses","confidenceScore":<0-1>,"evidence":"..."}]. ` +
			"Every candidate needs slug and title. On apply, a candidate that creates a feature needs componentSlug; " +
			"a component the product lacks is created, named from its --components entry when there is one. " +
			"Every dependency needs dependentSlug, the feature that depends, and prerequisiteSlug, the feature it depends on; " +
			"each names a candidate of this scan or an active feature of the product. kind defaults to requires: the dependent " +
			"does not work without the prerequisite; uses means that it also works without it. evidence becomes the note of " +
			"the dependency. The server takes at most 1000 dependencies per scan, 2000 characters of evidence each and 1 MiB " +
			"for the whole request. " +
			"Dependencies need " + ghostDependenciesBackend + ". An older server stores the candidates and drops the dependencies: " +
			"its response has no dependenciesTotal, and a warning on stderr says so, with --json too. It refuses a scan of " +
			"dependencies alone, and the command then fails with the error code unsupported. " +
			"The server may return warnings, for example when a candidate's slug matches an existing feature of the product: " +
			ghostWarningsHelp,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if product == "" {
				return fmt.Errorf("--product is required")
			}
			givenCandidates, givenDependencies := cmd.Flags().Changed("candidates"), cmd.Flags().Changed("dependencies")
			if !givenCandidates && !givenDependencies {
				return fmt.Errorf("--candidates or --candidates-file is required, unless --dependencies or --dependencies-file is given")
			}
			payload := map[string]any{"source": source}
			if givenCandidates {
				var candidatesData json.RawMessage
				if err := json.Unmarshal([]byte(candidates), &candidatesData); err != nil {
					return fmt.Errorf("--candidates must be a JSON array: %w", err)
				}
				payload["candidates"] = candidatesData
			}
			switch source {
			case "api", "mcp", "web_ui":
			default:
				return fmt.Errorf("--source must be one of: api, mcp, web_ui")
			}
			if components != "" {
				var componentsData json.RawMessage
				if err := json.Unmarshal([]byte(components), &componentsData); err != nil {
					return fmt.Errorf("--components must be a JSON array: %w", err)
				}
				payload["components"] = componentsData
			}
			var dependenciesData []json.RawMessage
			if givenDependencies {
				if err := json.Unmarshal([]byte(dependencies), &dependenciesData); err != nil {
					return fmt.Errorf("--dependencies must be a JSON array: %w", err)
				}
				payload["dependencies"] = dependenciesData
			}
			if repoURL != "" {
				payload["repoUrl"] = repoURL
			}
			if branch != "" {
				payload["branch"] = branch
			}
			body, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			raw, err := f.request(cmd.Context(), http.MethodPost, "/api/products/"+product+"/ghost/scans", body)
			if err != nil {
				return ghostScanError(err, len(dependenciesData))
			}
			var env struct {
				Scan struct {
					ID              string `json:"id"`
					CandidatesTotal int    `json:"candidates_total"`
				} `json:"scan"`
				DependenciesTotal *int            `json:"dependenciesTotal"`
				Warnings          []serverWarning `json:"warnings"`
			}
			_ = json.Unmarshal(raw, &env)
			if asJSON {
				err = printJSON(f.Out, raw)
			} else {
				counts := fmt.Sprintf("%d candidates", env.Scan.CandidatesTotal)
				if env.DependenciesTotal != nil {
					counts += fmt.Sprintf(", %d dependencies", *env.DependenciesTotal)
				}
				_, err = fmt.Fprintf(f.Out, "Created ghost scan %s (%s)\n", sanitizeTerminal(env.Scan.ID), counts)
			}
			if err != nil {
				return err
			}
			if len(dependenciesData) > 0 && env.DependenciesTotal == nil {
				if err := writeWarning(cmd.ErrOrStderr(), fmt.Sprintf("%s, so it stored none of the %d sent; they need %s", ghostDependenciesUnknown, len(dependenciesData), ghostDependenciesBackend)); err != nil {
					return err
				}
			}
			if asJSON {
				return nil
			}
			return writeWarnings(cmd.ErrOrStderr(), env.Warnings)
		},
	}
	cmd.Flags().StringVar(&product, "product", "", "product ID (required)")
	cmd.Flags().StringVar(&candidates, "candidates", "", `JSON array of candidate objects; each "description" is Markdown (required unless --candidates-file or --dependencies)`)
	cmd.Flags().StringVar(&components, "components", "", `optional JSON array of component objects; each "description" is Markdown`)
	cmd.Flags().StringVar(&dependencies, "dependencies", "", `optional JSON array of dependency objects; each "evidence" is plain text; a scan of dependencies alone needs no candidates`)
	cmd.Flags().StringVar(&repoURL, "repo-url", "", "repository URL")
	cmd.Flags().StringVar(&branch, "branch", "", "branch name")
	cmd.Flags().StringVar(&source, "source", "api", "scan source: api, mcp, or web_ui")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return withValueFiles(cmd, jsonFile("candidates"), jsonFile("components"), jsonFile("dependencies"))
}

func newGhostCandidatesCmd(f *Factory) *cobra.Command {
	var product string
	cmd := &cobra.Command{
		Use:          "candidates <scan-id>",
		Short:        "List feature candidates for a Ghost scan, ordered by confidence",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if product == "" {
				return fmt.Errorf("--product is required")
			}
			path := ghostScanPath(product, args[0]) + "/candidates"
			raw, err := f.listAll(cmd.Context(), path, nil, "ghost candidates")
			if err != nil {
				return err
			}
			var env struct {
				Data json.RawMessage `json:"data"`
			}
			if json.Unmarshal(raw, &env) == nil && bytes.HasPrefix(env.Data, []byte("[")) {
				return printJSON(f.Out, env.Data)
			}
			var firstPage []json.RawMessage
			if json.Unmarshal(raw, &firstPage) != nil {
				return printJSON(f.Out, raw)
			}
			raw, err = f.request(cmd.Context(), http.MethodGet, path+"?limit="+strconv.Itoa(legacyGhostCandidateLimit), nil)
			if err != nil {
				return err
			}
			return printJSON(f.Out, raw)
		},
	}
	cmd.Flags().StringVar(&product, "product", "", "product ID (required)")
	return jsonByDefault(cmd)
}

type ghostDependency struct {
	ID               string      `json:"id"`
	DependentSlug    string      `json:"dependent_slug"`
	PrerequisiteSlug string      `json:"prerequisite_slug"`
	Kind             string      `json:"kind"`
	ConfidenceScore  json.Number `json:"confidence_score"`
	Evidence         *string     `json:"evidence"`
	ReviewStatus     string      `json:"review_status"`
	ApplyAction      *string     `json:"apply_action"`
}

func newGhostDependenciesCmd(f *Factory) *cobra.Command {
	var product string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "dependencies <scan-id>",
		Short: "List the dependencies between features that a Ghost scan detected",
		Long: "List the dependencies between features that a Ghost scan detected, ordered by confidence; the command reads " +
			"every page. A row names the dependent feature and its prerequisite by slug, the kind (requires or uses), the " +
			"review status (pending, approved or rejected), the apply action, the confidence from 0 to 1, the id that " +
			"\"ghost batch\" takes in --approve-dependency-ids and --reject-dependency-ids, and the evidence. APPLY ACTION is " +
			"empty until the scan is applied: created means that the apply added the dependency, existing that the product " +
			"had it already. A dependency the apply skipped stays approved with an empty apply action. " +
			"The command needs " + ghostDependenciesBackend + "; against an older server it fails with the error code unsupported.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if product == "" {
				return fmt.Errorf("--product is required")
			}
			if err := requireGhostScanIDs(product, args[0]); err != nil {
				return err
			}
			scanPath := ghostScanPath(product, args[0])
			raw, err := f.listAll(cmd.Context(), scanPath+"/dependencies", nil, "ghost dependencies")
			if err != nil {
				return ghostDependencyRouteError(cmd.Context(), f, scanPath, err)
			}
			if asJSON {
				return printJSON(f.Out, raw)
			}
			var env struct {
				Data []ghostDependency `json:"data"`
			}
			if err := json.Unmarshal(raw, &env); err != nil {
				return fmt.Errorf("unexpected ghost dependencies response: %w", err)
			}
			tw := tabwriter.NewWriter(f.Out, 0, 2, 2, ' ', 0)
			fmt.Fprintln(tw, "DEPENDENT\tKIND\tPREREQUISITE\tREVIEW STATUS\tAPPLY ACTION\tCONFIDENCE\tID\tEVIDENCE")
			for _, d := range env.Data {
				fmt.Fprintln(tw, tableRow(d.DependentSlug, d.Kind, d.PrerequisiteSlug, d.ReviewStatus, strValue(d.ApplyAction),
					d.ConfidenceScore.String(), d.ID, dependencyNote(d.Evidence)))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&product, "product", "", "product ID (required)")
	cmd.Flags().BoolVar(&asJSON, "json", false, listJSONUsage)
	return cmd
}

func newGhostApproveCmd(f *Factory) *cobra.Command {
	var product string
	var asJSON bool
	cmd := &cobra.Command{
		Use:          "approve <scan-id> <candidate-id>",
		Short:        "Approve a Ghost feature candidate for creation as a real feature",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if product == "" {
				return fmt.Errorf("--product is required")
			}
			raw, err := f.request(cmd.Context(), http.MethodPost, "/api/products/"+product+"/ghost/scans/"+args[0]+"/candidates/"+args[1]+"/approve", nil)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(f.Out, raw)
			}
			_, err = fmt.Fprintf(f.Out, "Approved candidate %s\n", args[1])
			return err
		},
	}
	cmd.Flags().StringVar(&product, "product", "", "product ID (required)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

func newGhostRejectCmd(f *Factory) *cobra.Command {
	var product, reason string
	var asJSON bool
	cmd := &cobra.Command{
		Use:          "reject <scan-id> <candidate-id>",
		Short:        "Reject a Ghost feature candidate with optional reason",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if product == "" {
				return fmt.Errorf("--product is required")
			}
			payload := map[string]any{}
			if reason != "" {
				payload["reason"] = reason
			}
			body, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			raw, err := f.request(cmd.Context(), http.MethodPost, "/api/products/"+product+"/ghost/scans/"+args[0]+"/candidates/"+args[1]+"/reject", body)
			if err != nil {
				return err
			}
			if asJSON {
				return printJSON(f.Out, raw)
			}
			_, err = fmt.Fprintf(f.Out, "Rejected candidate %s\n", args[1])
			return err
		},
	}
	cmd.Flags().StringVar(&product, "product", "", "product ID (required)")
	cmd.Flags().StringVar(&reason, "reason", "", "rejection reason (plain text)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

type ghostRejection struct {
	ID     string `json:"id"`
	Reason string `json:"reason,omitempty"`
}

type ghostReview struct {
	Approve []string         `json:"approve"`
	Reject  []ghostRejection `json:"reject"`
}

func newGhostReview(approve, reject []string, reason string) ghostReview {
	rejections := make([]ghostRejection, 0, len(reject))
	for _, id := range reject {
		rejections = append(rejections, ghostRejection{ID: id, Reason: reason})
	}
	return ghostReview{Approve: approve, Reject: rejections}
}

func (r ghostReview) empty() bool { return len(r.Approve) == 0 && len(r.Reject) == 0 }

func (r ghostReview) send(ctx context.Context, f *Factory, path string) ([]byte, error) {
	body, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return f.request(ctx, http.MethodPost, path, body)
}

func (r ghostReview) sendForCandidates(ctx context.Context, f *Factory, scanPath string) ([]byte, error) {
	return r.send(ctx, f, scanPath+"/batch-review")
}

func (r ghostReview) sendForDependencies(ctx context.Context, f *Factory, scanPath string) ([]byte, error) {
	raw, err := r.send(ctx, f, scanPath+"/dependencies/batch-review")
	if err != nil {
		return nil, ghostDependencyRouteError(ctx, f, scanPath, err)
	}
	return raw, nil
}

func ghostIDs(cmd *cobra.Command, flag string) ([]string, error) {
	if !cmd.Flags().Changed(flag) {
		return nil, nil
	}
	value, _ := cmd.Flags().GetString(flag)
	var ids []string
	if err := json.Unmarshal([]byte(value), &ids); err != nil {
		return nil, fmt.Errorf("--%s must be a JSON array of UUIDs: %w", flag, err)
	}
	return ids, nil
}

func ghostUUIDs(cmd *cobra.Command, flag string) ([]string, error) {
	ids, err := ghostIDs(cmd, flag)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if !uuidFlagPattern.MatchString(id) {
			return nil, fmt.Errorf("--%s must be a JSON array of UUIDs, got %q", flag, sanitizeTerminal(id))
		}
	}
	return ids, nil
}

func ghostReviewCounts(raw []byte) string {
	var res struct {
		Approved int `json:"approved"`
		Rejected int `json:"rejected"`
	}
	_ = json.Unmarshal(raw, &res)
	return fmt.Sprintf("%d approved, %d rejected", res.Approved, res.Rejected)
}

func printGhostReview(w io.Writer, noun string, raw []byte) error {
	_, err := fmt.Fprintf(w, "%s complete: %s\n", noun, ghostReviewCounts(raw))
	return err
}

func printGhostReviewsJSON(w io.Writer, candidates, dependencies []byte) error {
	return printJSON(w, fmt.Appendf(nil, `{"candidates":%s,"dependencies":%s}`, jsonOrNull(candidates), jsonOrNull(dependencies)))
}

func jsonOrNull(raw []byte) []byte {
	if json.Valid(raw) {
		return raw
	}
	return []byte("null")
}

func ghostGotNoAnswer(err error) bool {
	var lost *url.Error
	return errors.As(err, &lost)
}

func ghostReviewVerdict(err error) string {
	if ghostGotNoAnswer(err) {
		return "got no answer, so it may be saved or not"
	}
	return "failed"
}

const (
	ghostCandidateReviewNoun  = "Batch review"
	ghostDependencyReviewNoun = "Dependency review"
)

func sendBothGhostReviews(ctx context.Context, f *Factory, scanPath string, candidates, dependencies ghostReview, asJSON bool) error {
	candidatesRaw, err := candidates.sendForCandidates(ctx, f, scanPath)
	if err != nil {
		return fmt.Errorf("the candidate review %s, and the dependency review was not sent: %w", ghostReviewVerdict(err), err)
	}
	saved := "the candidate review is saved (" + ghostReviewCounts(candidatesRaw) + ")"
	if !asJSON {
		if err := printGhostReview(f.Out, ghostCandidateReviewNoun, candidatesRaw); err != nil {
			return fmt.Errorf("%s, but the dependency review was not sent: %w", saved, err)
		}
	}
	dependenciesRaw, reviewErr := dependencies.sendForDependencies(ctx, f, scanPath)
	if asJSON {
		err = printGhostReviewsJSON(f.Out, candidatesRaw, dependenciesRaw)
	}
	switch {
	case reviewErr != nil:
		return fmt.Errorf("%s, but the dependency review %s: %w", saved, ghostReviewVerdict(reviewErr), reviewErr)
	case asJSON:
		return err
	}
	return printGhostReview(f.Out, ghostDependencyReviewNoun, dependenciesRaw)
}

func newGhostBatchCmd(f *Factory) *cobra.Command {
	var product, rejectReason string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "batch <scan-id>",
		Short: "Batch approve and/or reject multiple Ghost candidates and detected dependencies in one call",
		Long: "Batch approve and/or reject multiple Ghost candidates in a single call. Provide JSON arrays of candidate IDs to approve and reject. Much more efficient than approving/rejecting candidates individually. " +
			"--approve-dependency-ids and --reject-dependency-ids do the same for the dependencies that \"ghost dependencies\" lists; they need " + ghostDependenciesBackend + ". " +
			"A call that names candidates and dependencies sends two requests, the candidates first, and the two share no transaction: " +
			"when the second one fails, the candidate review stays saved, the command exits 1 and its error says what is saved. " +
			"With one of the two dependency flags --json prints one object that holds the responses as candidates and dependencies; " +
			"a kind is null when no id of it was given or its review failed. " +
			"The counts cover only what the server changed: it skips an id of another scan and a dependency that is applied already.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if product == "" {
				return fmt.Errorf("--product is required")
			}
			approve, err := ghostIDs(cmd, "approve-ids")
			if err != nil {
				return err
			}
			reject, err := ghostIDs(cmd, "reject-ids")
			if err != nil {
				return err
			}
			approveDependencies, err := ghostUUIDs(cmd, "approve-dependency-ids")
			if err != nil {
				return err
			}
			rejectDependencies, err := ghostUUIDs(cmd, "reject-dependency-ids")
			if err != nil {
				return err
			}
			candidates := newGhostReview(approve, reject, rejectReason)
			dependencies := newGhostReview(approveDependencies, rejectDependencies, rejectReason)
			scanPath := ghostScanPath(product, args[0])
			switch {
			case candidates.empty() && dependencies.empty():
				return fmt.Errorf("at least one of --approve-ids, --reject-ids, --approve-dependency-ids or --reject-dependency-ids is required")
			case dependencies.empty():
				raw, err := candidates.sendForCandidates(cmd.Context(), f, scanPath)
				switch {
				case err != nil:
					return err
				case !asJSON:
					return printGhostReview(f.Out, ghostCandidateReviewNoun, raw)
				case cmd.Flags().Changed("approve-dependency-ids") || cmd.Flags().Changed("reject-dependency-ids"):
					return printGhostReviewsJSON(f.Out, raw, nil)
				}
				return printJSON(f.Out, raw)
			case candidates.empty():
				raw, err := dependencies.sendForDependencies(cmd.Context(), f, scanPath)
				switch {
				case err != nil:
					return err
				case asJSON:
					return printGhostReviewsJSON(f.Out, nil, raw)
				}
				return printGhostReview(f.Out, ghostDependencyReviewNoun, raw)
			}
			return sendBothGhostReviews(cmd.Context(), f, scanPath, candidates, dependencies, asJSON)
		},
	}
	cmd.Flags().StringVar(&product, "product", "", "product ID (required)")
	cmd.Flags().String("approve-ids", "", "JSON array of candidate UUIDs to approve")
	cmd.Flags().String("reject-ids", "", "JSON array of candidate UUIDs to reject")
	cmd.Flags().String("approve-dependency-ids", "", "JSON array of detected dependency UUIDs to approve")
	cmd.Flags().String("reject-dependency-ids", "", "JSON array of detected dependency UUIDs to reject")
	cmd.Flags().StringVar(&rejectReason, "reject-reason", "", "reason for rejecting candidates and dependencies (plain text) (applies to all rejected)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return cmd
}

type ghostExpected struct {
	CandidateIDs  []string `json:"candidateIds"`
	DependencyIDs []string `json:"dependencyIds"`
}

type ghostApplyRequest struct {
	ApplyIDs []string      `json:"applyIds,omitempty"`
	Expected ghostExpected `json:"expected"`
}

func (r ghostApplyRequest) send(ctx context.Context, f *Factory, path string) ([]byte, error) {
	body, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return f.request(ctx, http.MethodPost, path, body)
}

func ghostExpectedIDs(cmd *cobra.Command, flag string) ([]string, error) {
	ids, err := ghostUUIDs(cmd, flag)
	if err == nil && ids == nil {
		err = fmt.Errorf("--%s must be a JSON array of UUIDs, got null", flag)
	}
	return ids, err
}

func ghostExpectedState(cmd *cobra.Command) (*ghostExpected, error) {
	const candidatesFlag, dependenciesFlag = "expect-candidate-ids", "expect-dependency-ids"
	given := cmd.Flags().Changed(candidatesFlag)
	if given != cmd.Flags().Changed(dependenciesFlag) {
		return nil, fmt.Errorf("--%s and --%s go together; pass '[]' when one of them names nothing", candidatesFlag, dependenciesFlag)
	}
	if !given {
		return nil, nil
	}
	candidates, err := ghostExpectedIDs(cmd, candidatesFlag)
	if err != nil {
		return nil, err
	}
	dependencies, err := ghostExpectedIDs(cmd, dependenciesFlag)
	if err != nil {
		return nil, err
	}
	return &ghostExpected{CandidateIDs: candidates, DependencyIDs: dependencies}, nil
}

func requireGhostComparison(ctx context.Context, f *Factory, path string) error {
	_, err := ghostApplyRequest{
		ApplyIDs: []string{absentGhostCandidate},
		Expected: ghostExpected{CandidateIDs: []string{absentGhostCandidate}, DependencyIDs: []string{}},
	}.send(ctx, f, path)
	if err == nil {
		return errors.New("this server ran the apply without comparing the scan with the expected ids; look at the scan before you go on")
	}
	e, ok := apiErrorOf(err)
	switch {
	case ok && e.code == ghostScanChanged:
		return nil
	case ok && e.status == http.StatusBadRequest && e.code == "bad_request":
		return &codedError{code: codeUnsupported, message: "this server does not compare the scan with the expected ids, so nothing was applied; that needs " + ghostComparisonBackend}
	case ghostGotNoAnswer(err):
		return fmt.Errorf("the check before the apply got no answer, so nothing was applied: %w", err)
	}
	return err
}

func applyGhostScan(ctx context.Context, f *Factory, path string, expected *ghostExpected) ([]byte, error) {
	if expected == nil {
		return f.request(ctx, http.MethodPost, path, nil)
	}
	if err := requireGhostComparison(ctx, f, path); err != nil {
		return nil, err
	}
	raw, err := ghostApplyRequest{ApplyIDs: expected.CandidateIDs, Expected: *expected}.send(ctx, f, path)
	e, ok := apiErrorOf(err)
	switch {
	case ok && e.code == ghostScanChanged:
		return nil, fmt.Errorf("nothing was applied: %w", err)
	case ghostGotNoAnswer(err):
		return nil, fmt.Errorf("the apply got no answer, so it may have run or not: %w", err)
	}
	return raw, err
}

type ghostApplyResult struct {
	FeaturesCreated      int               `json:"featuresCreated"`
	FeaturesEnriched     int               `json:"featuresEnriched"`
	ComponentsCreated    int               `json:"componentsCreated"`
	DependenciesCreated  *int              `json:"dependenciesCreated"`
	DependenciesExisting *int              `json:"dependenciesExisting"`
	DependenciesSkipped  *int              `json:"dependenciesSkipped"`
	Warnings             []json.RawMessage `json:"warnings"`
}

func (r ghostApplyResult) summary() string {
	counts := fmt.Sprintf("%d features created, %d enriched, %d components created", r.FeaturesCreated, r.FeaturesEnriched, r.ComponentsCreated)
	if r.DependenciesCreated == nil || r.DependenciesExisting == nil || r.DependenciesSkipped == nil {
		return counts
	}
	created, existing, skipped := *r.DependenciesCreated, *r.DependenciesExisting, *r.DependenciesSkipped
	counts += fmt.Sprintf(", %d dependencies created, %d existing, %d skipped", created, existing, skipped)
	if r.FeaturesCreated+r.FeaturesEnriched+r.ComponentsCreated+created+existing+skipped == 0 {
		counts += "; nothing approved was waiting, so the apply only completed the scan"
	}
	return counts
}

func distinctUUIDs(ids []string) int {
	distinct := map[string]bool{}
	for _, id := range ids {
		distinct[strings.ToLower(id)] = true
	}
	return len(distinct)
}

func (r ghostApplyResult) requireExpected(expected ghostExpected) error {
	candidates, dependencies := r.FeaturesCreated+r.FeaturesEnriched, 0
	for _, count := range []*int{r.DependenciesCreated, r.DependenciesExisting, r.DependenciesSkipped} {
		if count != nil {
			dependencies += *count
		}
	}
	wantCandidates, wantDependencies := distinctUUIDs(expected.CandidateIDs), distinctUUIDs(expected.DependencyIDs)
	if candidates == wantCandidates && dependencies == wantDependencies {
		return nil
	}
	return fmt.Errorf("the apply took %d candidates and %d dependencies, but %d candidates and %d dependencies were expected; look at the scan before you go on", candidates, dependencies, wantCandidates, wantDependencies)
}

func (r ghostApplyResult) print(out, warnings io.Writer, scan string) error {
	if _, err := fmt.Fprintf(out, "Applied scan %s: %s\n", scan, r.summary()); err != nil {
		return err
	}
	for _, warning := range r.Warnings {
		if err := writeWarning(warnings, ghostApplyWarning(warning)); err != nil {
			return err
		}
	}
	return nil
}

func ghostApplyWarning(data json.RawMessage) string {
	var warning serverWarning
	_ = json.Unmarshal(data, &warning)
	message := strings.TrimSpace(warning.Message)
	var dependency struct {
		DependentSlug    string `json:"dependentSlug"`
		PrerequisiteSlug string `json:"prerequisiteSlug"`
	}
	if json.Unmarshal(data, &dependency) != nil || dependency.DependentSlug == "" || dependency.PrerequisiteSlug == "" {
		return message
	}
	dependent, prerequisite := "'"+dependency.DependentSlug+"'", "'"+dependency.PrerequisiteSlug+"'"
	if strings.Contains(message, dependent) && strings.Contains(message, prerequisite) {
		return message
	}
	if message == "" {
		message = "no reason given"
	}
	return "the dependency of " + dependent + " on " + prerequisite + ": " + message
}

func newGhostApplyCmd(f *Factory) *cobra.Command {
	var product string
	var enrichExisting, asJSON bool
	cmd := &cobra.Command{
		Use:   "apply <scan-id>",
		Short: "Apply all approved Ghost candidates and dependencies",
		Long: "Apply all approved Ghost candidates as real features. Creates features, components, and links test/doc/source files. Set --enrich-existing when the product already has features defined - this links discovered tests, docs, and source files to matching existing features (by slug) instead of failing with a conflict error. Use --enrich-existing by default unless this is the very first scan on an empty product. " +
			"An apply completes the scan, even when candidates or dependencies are still undecided, so finish the review first. " +
			"With " + ghostDependenciesBackend + " the same apply adds the approved dependencies. It can apply dependencies alone, and on a partly applied scan with nothing approved left it only completes the scan. A dependency the product has already stays unchanged, and one that cannot be added is skipped with a warning that names both features; the rest is still applied. " +
			"To apply only what a person has seen, name it: --expect-candidate-ids lists every approved candidate without a feature, --expect-dependency-ids every approved dependency that is not applied yet, and '[]' stands for none. If the lists do not match what waits for the apply, for example because somebody approved more or withdrew an approval, nothing is applied and the command fails with the error code " + ghostScanChanged + ". " +
			"The comparison needs " + ghostComparisonBackend + "; against an older one the command applies nothing and fails with the error code " + codeUnsupported + ". Without the two flags the apply takes everything that is approved by then. " +
			"What a completed scan left out goes into a new scan, or for a dependency into \"dependencies add\". An admin can reopen the scan with a rollback in the Zensu web app, but that permanently deletes the features and dependencies the apply created. " +
			"The server may return warnings, for example when it could not use the scan's repository and linked the source files without one: " + ghostWarningsHelp,
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if product == "" {
				return fmt.Errorf("--product is required")
			}
			expected, err := ghostExpectedState(cmd)
			if err == nil && expected != nil {
				err = requireGhostScanIDs(product, args[0])
			}
			if err != nil {
				return err
			}
			path := ghostScanPath(product, args[0]) + "/apply"
			if enrichExisting {
				path += "?enrich_existing=true"
			}
			raw, err := applyGhostScan(cmd.Context(), f, path, expected)
			if err != nil {
				return err
			}
			var res ghostApplyResult
			_ = json.Unmarshal(raw, &res)
			if asJSON {
				err = printJSON(f.Out, raw)
			} else {
				err = res.print(f.Out, cmd.ErrOrStderr(), args[0])
			}
			if err != nil || expected == nil {
				return err
			}
			return res.requireExpected(*expected)
		},
	}
	cmd.Flags().StringVar(&product, "product", "", "product ID (required)")
	cmd.Flags().BoolVar(&enrichExisting, "enrich-existing", false, "enrich matching existing features instead of failing on slug conflict")
	cmd.Flags().String("expect-candidate-ids", "", "JSON array of the approved candidate UUIDs you expect to be applied; only with --expect-dependency-ids")
	cmd.Flags().String("expect-dependency-ids", "", "JSON array of the approved dependency UUIDs you expect to be applied; only with --expect-candidate-ids")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return withValueFiles(cmd, jsonFile("expect-candidate-ids"), jsonFile("expect-dependency-ids"))
}
