package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

const dependenciesHelp = "A dependency says that one feature, the dependent, depends on another feature of the same product, " +
	"the prerequisite. Its kind is requires when the dependent does not work without the prerequisite, and uses when it " +
	"also works without it. A requires dependency is blocking while its prerequisite is not released."

const dependencyFeatureUsage = "as KEY-N or UUID"

type dependencyFeature struct {
	Ref       string `json:"ref"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	Lifecycle string `json:"lifecycle"`
}

type dependencyItem struct {
	ID           string            `json:"id"`
	Kind         string            `json:"kind"`
	Note         *string           `json:"note"`
	Source       string            `json:"source"`
	Blocking     bool              `json:"blocking"`
	Feature      dependencyFeature `json:"feature"`
	Dependent    dependencyFeature `json:"dependent"`
	Prerequisite dependencyFeature `json:"prerequisite"`
}

type dependencyFeatureRef struct {
	key string
	id  string
}

func parseDependencyFeatureRef(flag, value string) (dependencyFeatureRef, error) {
	if key, ok := canonicalFeatureKey(value); ok {
		return dependencyFeatureRef{key: key}, nil
	}
	if uuidFlagPattern.MatchString(value) {
		return dependencyFeatureRef{id: value}, nil
	}
	return dependencyFeatureRef{}, fmt.Errorf("--%s must be a KEY-N reference or a UUID, got %q", flag, sanitizeTerminal(value))
}

func (r dependencyFeatureRef) label() string {
	if r.key != "" {
		return r.key
	}
	return r.id
}

func (r dependencyFeatureRef) resolve(ctx context.Context, f *Factory) (string, error) {
	if r.key == "" {
		return r.id, nil
	}
	id, err := resolveFeatureRef(ctx, f, r.key)
	if err != nil {
		return "", err
	}
	if !uuidFlagPattern.MatchString(id) {
		return "", fmt.Errorf("resolve %s: unexpected response", r.key)
	}
	return id, nil
}

func dependencyFeatureArg(flagValue string, args []string, more int) (string, []string, error) {
	feature, rest := subfeatureFeatureID(flagValue, args)
	if len(rest) > more {
		return "", nil, fmt.Errorf("the feature is given twice; pass it as an argument or with --feature, not both")
	}
	return feature, rest, nil
}

func dependencyFeatureLabel(ft dependencyFeature) string {
	return strings.TrimSpace(ft.Ref + " " + ft.Title)
}

func dependencyFeatureStatus(ft dependencyFeature) string {
	if ft.Lifecycle == "" || ft.Lifecycle == "active" {
		return ft.Status
	}
	return strings.TrimSpace(ft.Status + " (" + ft.Lifecycle + ")")
}

func dependencyBlocking(blocking bool) string {
	if blocking {
		return "yes"
	}
	return "no"
}

func dependencyNote(note *string) string {
	return strings.Join(strings.Fields(strValue(note)), " ")
}

func NewDependenciesCmd(f *Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "dependencies",
		Aliases: []string{"deps"},
		Short:   "Manage dependencies between features",
		Long:    "Manage the declared dependencies between the features of a product. " + dependenciesHelp,
	}
	cmd.AddCommand(
		newDependenciesListCmd(f),
		newDependenciesAddCmd(f),
		newDependenciesUpdateCmd(f),
		newDependenciesRemoveCmd(f),
	)
	return cmd
}

type dependencyTarget struct {
	feature      dependencyFeatureRef
	dependencyID string
}

func parseDependencyTarget(flagValue string, args []string) (dependencyTarget, error) {
	value, rest, err := dependencyFeatureArg(flagValue, args, 1)
	if err != nil {
		return dependencyTarget{}, err
	}
	if len(rest) == 0 {
		return dependencyTarget{}, fmt.Errorf("pass the feature and the dependency id; the feature also goes with --feature")
	}
	if !uuidFlagPattern.MatchString(rest[0]) {
		return dependencyTarget{}, fmt.Errorf("the dependency id must be a UUID, got %q", sanitizeTerminal(rest[0]))
	}
	feature, err := parseDependencyFeatureRef("feature", value)
	if err != nil {
		return dependencyTarget{}, err
	}
	return dependencyTarget{feature: feature, dependencyID: rest[0]}, nil
}

func (t dependencyTarget) path(featureID string) string {
	return "/api/features/" + featureID + "/dependencies/" + t.dependencyID
}

func dependencyCycleError(err error) error {
	e, ok := apiErrorOf(err)
	if !ok || e.code != "dependency_cycle" {
		return err
	}
	var body struct {
		Path []struct {
			Ref string `json:"ref"`
		} `json:"path"`
	}
	if json.Unmarshal(e.raw, &body) != nil || len(body.Path) == 0 {
		return err
	}
	refs := make([]string, 0, len(body.Path)+1)
	for _, step := range body.Path {
		ref := strings.TrimSpace(sanitizeTerminal(step.Ref))
		if ref == "" {
			return err
		}
		refs = append(refs, ref)
	}
	refs = append(refs, refs[0])
	plain := sanitizeTerminal(excerpt("this dependency would close a cycle of requires dependencies: " + strings.Join(refs, " requires ")))
	return &apiStatusError{status: e.status, code: e.code, text: plain + " " + statusSuffix(e.status, e.printableCode()), plain: plain, raw: e.raw}
}

func dependencyAddedLine(d dependencyItem, dependent, prerequisite dependencyFeatureRef) string {
	other := dependencyFeatureLabel(d.Feature)
	if other == "" {
		other = prerequisite.label()
	}
	kind := d.Kind
	if kind == "" {
		kind = "depends on"
	}
	line := "Added dependency"
	if d.ID != "" {
		line += " " + d.ID
	}
	line += fmt.Sprintf(": %s %s %s", dependent.label(), kind, other)
	var state []string
	if status := dependencyFeatureStatus(d.Feature); status != "" {
		state = append(state, status)
	}
	if d.Blocking {
		state = append(state, "blocking")
	}
	if len(state) > 0 {
		line += " (" + strings.Join(state, ", ") + ")"
	}
	return sanitizeTerminal(line)
}

func newDependenciesAddCmd(f *Factory) *cobra.Command {
	var feature, on, kind, note string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "add [feature]",
		Short: "Declare that a feature depends on another feature",
		Long: "Declare that a feature depends on another feature of the same product. The feature named first is the " +
			"dependent, --on names the prerequisite. " + dependenciesHelp + " The server refuses a dependency that exists " +
			"already (dependency_exists), one on the feature itself (dependency_self), one between a feature and its own " +
			"sub-feature (dependency_parent_child), a prerequisite of another product (dependency_cross_product) or one it " +
			"does not find (dependency_prerequisite_not_found), more than 500 dependencies of a feature per direction " +
			"(dependency_limit_reached) and a requires dependency that would close a cycle of requires dependencies " +
			"(dependency_cycle); that error names the cycle. A uses dependency may close a cycle.",
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			value, _, err := dependencyFeatureArg(feature, args, 0)
			if err != nil {
				return err
			}
			if value == "" {
				return fmt.Errorf("pass the dependent feature, as an argument or with --feature")
			}
			if on == "" {
				return fmt.Errorf("--on is required")
			}
			dependent, err := parseDependencyFeatureRef("feature", value)
			if err != nil {
				return err
			}
			prerequisite, err := parseDependencyFeatureRef("on", on)
			if err != nil {
				return err
			}
			dependentID, err := dependent.resolve(cmd.Context(), f)
			if err != nil {
				return err
			}
			prerequisiteID, err := prerequisite.resolve(cmd.Context(), f)
			if err != nil {
				return err
			}
			payload := map[string]string{"dependsOnFeatureId": prerequisiteID}
			if cmd.Flags().Changed("kind") {
				payload["kind"] = kind
			}
			if cmd.Flags().Changed("note") {
				payload["note"] = note
			}
			body, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			raw, err := f.request(cmd.Context(), http.MethodPost, "/api/features/"+dependentID+"/dependencies", body)
			if err != nil {
				return dependencyCycleError(err)
			}
			if asJSON {
				return printJSON(f.Out, raw)
			}
			var d dependencyItem
			_ = json.Unmarshal(raw, &d)
			_, err = fmt.Fprintln(f.Out, dependencyAddedLine(d, dependent, prerequisite))
			return err
		},
	}
	cmd.Flags().StringVar(&feature, "feature", "", "dependent feature, "+dependencyFeatureUsage+" (required; or pass as positional arg)")
	cmd.Flags().StringVar(&on, "on", "", "prerequisite feature, "+dependencyFeatureUsage+" (required)")
	cmd.Flags().StringVar(&kind, "kind", "", "kind of the dependency: requires|uses (default: requires)")
	cmd.Flags().StringVar(&note, "note", "", "why the dependency exists, at most 2000 characters (plain text)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return withValueFiles(cmd, textFile("note"))
}

func newDependenciesUpdateCmd(f *Factory) *cobra.Command {
	var feature, kind, note string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "update [feature] <dependency-id>",
		Short: "Change the kind or the note of a dependency",
		Long: "Change the kind or the note of a dependency; only the given flags change. Name one of the dependency's two " +
			"features, the dependent or the prerequisite, and the dependency id that list shows. Changing a uses dependency " +
			"to requires is refused when it would close a cycle of requires dependencies (dependency_cycle); that error " +
			"names the cycle. " + dependenciesHelp,
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			target, err := parseDependencyTarget(feature, args)
			if err != nil {
				return err
			}
			payload := map[string]string{}
			if cmd.Flags().Changed("kind") {
				payload["kind"] = kind
			}
			if cmd.Flags().Changed("note") {
				payload["note"] = note
			}
			if len(payload) == 0 {
				return fmt.Errorf("nothing to update: pass --kind, --note or --note-file")
			}
			featureID, err := target.feature.resolve(cmd.Context(), f)
			if err != nil {
				return err
			}
			body, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			raw, err := f.request(cmd.Context(), http.MethodPatch, target.path(featureID), body)
			if err != nil {
				return dependencyCycleError(err)
			}
			if asJSON {
				return printJSON(f.Out, raw)
			}
			var d dependencyItem
			_ = json.Unmarshal(raw, &d)
			line := "Updated dependency " + target.dependencyID
			if d.Kind != "" {
				line += ": " + d.Kind
				if d.Blocking {
					line += ", blocking"
				}
			}
			_, err = fmt.Fprintln(f.Out, sanitizeTerminal(line))
			return err
		},
	}
	cmd.Flags().StringVar(&feature, "feature", "", "one of the dependency's two features, "+dependencyFeatureUsage+" (required; or pass as positional arg)")
	cmd.Flags().StringVar(&kind, "kind", "", "new kind: requires|uses")
	cmd.Flags().StringVar(&note, "note", "", `new note, at most 2000 characters (plain text); pass "" to clear`)
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON")
	return withValueFiles(cmd, textFile("note"))
}

func newDependenciesRemoveCmd(f *Factory) *cobra.Command {
	var feature string
	cmd := &cobra.Command{
		Use:   "remove [feature] <dependency-id>",
		Short: "Remove a dependency",
		Long: "Remove a dependency. Name one of the dependency's two features, the dependent or the prerequisite, and the " +
			"dependency id that list shows; through the prerequisite a dependency of an archived feature can be removed too.",
		Args:         cobra.RangeArgs(1, 2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			target, err := parseDependencyTarget(feature, args)
			if err != nil {
				return err
			}
			featureID, err := target.feature.resolve(cmd.Context(), f)
			if err != nil {
				return err
			}
			if _, err := f.request(cmd.Context(), http.MethodDelete, target.path(featureID), nil); err != nil {
				return err
			}
			_, err = fmt.Fprintf(f.Out, "Removed dependency %s\n", target.dependencyID)
			return err
		},
	}
	cmd.Flags().StringVar(&feature, "feature", "", "one of the dependency's two features, "+dependencyFeatureUsage+" (required; or pass as positional arg)")
	return cmd
}

func newDependenciesListCmd(f *Factory) *cobra.Command {
	var feature, product string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list [feature]",
		Short: "List the dependencies of a feature or of a whole product",
		Long: "List the dependencies of a feature in both directions: the features it depends on and the features that " +
			"depend on it. BLOCKING is yes while a requires prerequisite is not released: in a \"depends on\" row the listed " +
			"feature blocks this one, in a \"required by\" row this feature blocks the listed one. The server returns at most " +
			"500 dependencies per direction; when it cut the list off, a \"warning: <message>\" line on stderr says so, and " +
			"--json keeps the response's truncated field. With --product instead of a feature, list every dependency of " +
			"the product; that form reads every page. " + dependenciesHelp,
		Args:         cobra.MaximumNArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			ref, _, err := dependencyFeatureArg(feature, args, 0)
			if err != nil {
				return err
			}
			switch {
			case ref == "" && product == "":
				return fmt.Errorf("pass a feature, as an argument or with --feature, or --product")
			case ref != "" && product != "":
				return fmt.Errorf("pass a feature or --product, not both")
			case product != "":
				return listProductDependencies(cmd, f, product, asJSON)
			}
			return listFeatureDependencies(cmd, f, ref, asJSON)
		},
	}
	cmd.Flags().StringVar(&feature, "feature", "", "feature whose dependencies to list, "+dependencyFeatureUsage+" (or pass as positional arg)")
	cmd.Flags().StringVar(&product, "product", "", "product UUID; lists every dependency of the product instead of one feature's")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output raw JSON: the server's response for a feature, one envelope of all pages (data, total, page, perPage) with --product")
	return cmd
}

func listFeatureDependencies(cmd *cobra.Command, f *Factory, value string, asJSON bool) error {
	ref, err := parseDependencyFeatureRef("feature", value)
	if err != nil {
		return err
	}
	featureID, err := ref.resolve(cmd.Context(), f)
	if err != nil {
		return err
	}
	raw, err := f.request(cmd.Context(), http.MethodGet, "/api/features/"+featureID+"/dependencies", nil)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(f.Out, raw)
	}
	var res struct {
		DependsOn  []dependencyItem `json:"depends_on"`
		RequiredBy []dependencyItem `json:"required_by"`
		Truncated  bool             `json:"truncated"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return fmt.Errorf("unexpected dependencies response: %w", err)
	}
	tw := tabwriter.NewWriter(f.Out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "DIRECTION\tKIND\tFEATURE\tTITLE\tSTATUS\tBLOCKING\tSOURCE\tID\tNOTE")
	for _, direction := range []struct {
		name string
		rows []dependencyItem
	}{{"depends on", res.DependsOn}, {"required by", res.RequiredBy}} {
		for _, d := range direction.rows {
			fmt.Fprintln(tw, tableRow(direction.name, d.Kind, d.Feature.Ref, d.Feature.Title, dependencyFeatureStatus(d.Feature),
				dependencyBlocking(d.Blocking), d.Source, d.ID, dependencyNote(d.Note)))
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if !res.Truncated {
		return nil
	}
	return writeWarning(cmd.ErrOrStderr(), `the server cut this list off, so dependencies are missing; "zensu dependencies list --product <product-id>" reads every dependency of the product`)
}

func listProductDependencies(cmd *cobra.Command, f *Factory, product string, asJSON bool) error {
	if err := requireUUIDFlag("product", product); err != nil {
		return err
	}
	raw, err := f.listAll(cmd.Context(), "/api/products/"+product+"/feature-dependencies", nil, "dependencies")
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(f.Out, raw)
	}
	var env struct {
		Data []dependencyItem `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("unexpected dependencies response: %w", err)
	}
	tw := tabwriter.NewWriter(f.Out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "DEPENDENT\tKIND\tPREREQUISITE\tPREREQUISITE STATUS\tBLOCKING\tSOURCE\tID\tNOTE")
	for _, d := range env.Data {
		fmt.Fprintln(tw, tableRow(dependencyFeatureLabel(d.Dependent), d.Kind, dependencyFeatureLabel(d.Prerequisite),
			dependencyFeatureStatus(d.Prerequisite), dependencyBlocking(d.Blocking), d.Source, d.ID, dependencyNote(d.Note)))
	}
	return tw.Flush()
}
