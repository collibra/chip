// Package delete_dq_rule_template implements the
// delete_data_quality_rule_template MCP tool: it retires a custom rule template
// and decides, explicitly, what happens to the rules deployed from it.
//
// The DQ delete endpoint answers success for a template that does not exist, so
// the tool checks existence first and never reports such a template as deleted.
package delete_dq_rule_template

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/collibra/chip/pkg/chip"
	"github.com/collibra/chip/pkg/clients"
	"github.com/collibra/chip/pkg/tools/dqtemplate"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// OutputStatus is the overall outcome of a delete_data_quality_rule_template call.
type OutputStatus string

const (
	// StatusSuccess means the template was deleted and each deployed rule was
	// handled as asked.
	StatusSuccess OutputStatus = "success"
	// StatusPreview means confirm was not set: nothing was written.
	StatusPreview OutputStatus = "preview"
	// StatusNotFound means no template has that name. Nothing was deleted.
	StatusNotFound OutputStatus = "not_found"
	// StatusRefused means the delete is not allowed as asked — rules are
	// deployed and deployedRules is 'refuse', or the template is built-in.
	// Nothing was written.
	StatusRefused OutputStatus = "refused"
	// StatusPartial means some deployed rules could not be detached, so the
	// template was NOT deleted; the rules that were detached stay standalone.
	StatusPartial OutputStatus = "partial"
	// StatusValidationError means the inputs failed validation before any call.
	StatusValidationError OutputStatus = "validation_error"
	// StatusError means the delete failed due to a downstream error.
	StatusError OutputStatus = "error"
)

// What happens to the rules deployed from the template.
const (
	DeployedRulesRefuse = "refuse"
	DeployedRulesDelete = "delete"
	DeployedRulesKeep   = "keep"
)

// Per-rule fates, planned in the preview and reported after the delete.
const (
	FateDeleted    = "deleted"
	FateStandalone = "standalone"
	FateNotDone    = "not_detached"
	// FateUnlinked means the service reported the rule was already not linked
	// to the template, so the delete cannot affect it.
	FateUnlinked = "already_unlinked"
)

// Input is the tool's typed input.
type Input struct {
	Name          string `json:"name" jsonschema:"Required. Name of the custom rule template to delete, e.g. 'not_negative'."`
	DeployedRules string `json:"deployedRules,omitempty" jsonschema:"Optional. What happens to the rules deployed from the template: 'refuse' (default) deletes nothing when any rule is deployed and returns them; 'delete' deletes every deployed rule together with its run history; 'keep' unlinks each deployed rule first so it stays as a standalone rule, then deletes the template."`
	Confirm       bool   `json:"confirm,omitempty" jsonschema:"Safety checkpoint. false (default) returns a PREVIEW of the template, its deployed rules and what will happen to each, and deletes NOTHING. Set true to delete after the user has approved the preview."`
}

// Template identifies the template being deleted.
type Template struct {
	ID          string   `json:"id"`
	Name        string   `json:"ruleTemplateName"`
	Description string   `json:"description,omitempty"`
	SQL         string   `json:"sql,omitempty"`
	Dimensions  []string `json:"dimensions,omitempty"`
}

// RuleFate is what happens, or happened, to one deployed rule.
type RuleFate struct {
	JobName    string `json:"jobName"`
	RuleName   string `json:"ruleName"`
	ColumnName string `json:"columnName,omitempty"`
	Fate       string `json:"fate" jsonschema:"'deleted' (the rule and its run history are removed), 'standalone' (the rule is kept, no longer linked to any template), 'already_unlinked' (the service reports the rule was no longer linked, so the delete does not affect it) or 'not_detached' (unlinking failed; the rule is unchanged)."`
	Reason     string `json:"reason,omitempty" jsonschema:"Why a rule was not detached."`
}

// Output is the typed response.
type Output struct {
	Status            OutputStatus `json:"status" jsonschema:"'preview' (nothing deleted); 'success' (template deleted); 'not_found' (no such template, nothing deleted); 'refused' (nothing deleted, see message); 'partial' (some rules could not be detached, template NOT deleted); 'validation_error'; 'error'."`
	Message           string       `json:"message" jsonschema:"Human-readable summary."`
	Template          *Template    `json:"template,omitempty" jsonschema:"The template this call is about."`
	DeployedRuleCount int          `json:"deployedRuleCount" jsonschema:"How many rules are deployed from the template."`
	Rules             []RuleFate   `json:"rules,omitempty" jsonschema:"Each deployed rule with what will happen (preview) or what happened (after confirm). Listed without a fate when refused."`
	TemplateDeleted   bool         `json:"templateDeleted" jsonschema:"True only when the template existed and has been deleted by this call."`
	ClosestMatches    []string     `json:"closestMatches,omitempty" jsonschema:"Existing template names closest to an unknown name."`
	Warnings          []string     `json:"warnings,omitempty" jsonschema:"What the user must accept before confirming."`
	Guidance          string       `json:"guidance,omitempty" jsonschema:"What to do next."`
}

// NewTool returns the registered tool.
func NewTool(collibraClient *http.Client) *chip.Tool[Input, Output] {
	return &chip.Tool[Input, Output]{
		Name:  "delete_data_quality_rule_template",
		Title: "Delete Data Quality Rule Template",
		Description: "Delete (retire) a custom data quality rule template — a reusable SQL check deployed as concrete rules (Collibra calls them 'monitors') on data quality jobs (a job, also called a 'dataset', is a saved check on ONE database table). " +
			"deployedRules decides what happens to the rules deployed from it: 'refuse' (default) deletes nothing while any rule is deployed and returns their count and list; " +
			"'delete' removes every deployed rule AND its run history together with the template; 'keep' unlinks each deployed rule first, turning it into a standalone rule that no longer follows any template, then deletes the template. " +
			"WARNING: 'delete' cannot be undone and loses rule history; 'keep' cannot be undone either — a standalone rule cannot be linked back to a template. " +
			"Built around a confirm checkpoint: confirm=false (default) deletes nothing and previews the template, its deployed rules and what will happen to each; confirm=true deletes and reports the outcome per rule and whether the template was deleted. " +
			"Refuses: an unknown template (reported as not found with the closest names, never as deleted), and built-in (system) templates. " +
			"To change a template instead use edit_data_quality_rule_template; to unlink only some rules use remove_data_quality_rule_template_link. Requires permission to manage rule templates. " +
			"Example user requests: \"Delete the not_negative template.\"; \"Retire valid_email but keep the rules it created.\"; \"Remove the old_dates template and all its rules.\"",
		Handler:     handler(collibraClient),
		Permissions: []string{},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: chip.Ptr(true), IdempotentHint: true, OpenWorldHint: chip.Ptr(false)},
	}
}

func handler(collibraClient *http.Client) chip.ToolHandlerFunc[Input, Output] {
	return func(ctx context.Context, input Input) (Output, error) {
		name := strings.TrimSpace(input.Name)
		mode, out := deployedRulesMode(name, input.DeployedRules)
		if out != nil {
			return *out, nil
		}

		// Existence first: the DELETE endpoint answers success for a missing
		// template, so its answer can never prove a deletion.
		stored, closest, err := dqtemplate.FindTemplate(ctx, collibraClient, name)
		if err != nil {
			return *downstreamError(err, "reading the template", false), nil
		}
		if stored == nil {
			return Output{
				Status:         StatusNotFound,
				Message:        dqtemplate.NotFoundMessage(name, closest) + " It does not exist, so nothing was deleted.",
				ClosestMatches: closest,
				Guidance:       "Confirm with the user which template they mean and call again with that name.",
			}, nil
		}
		template := toTemplate(stored)
		if stored.IsSystem {
			return Output{
				Status:   StatusRefused,
				Message:  fmt.Sprintf("Rule template %q is built-in (system) and cannot be deleted. Nothing was deleted.", stored.Name),
				Template: template,
				Guidance: "Built-in templates are part of the product. Only custom templates can be deleted.",
			}, nil
		}

		deployments, err := clients.ListDQRuleTemplateDeployments(ctx, collibraClient, stored.Name)
		if err != nil {
			return *downstreamError(err, "reading the template's deployed rules", false), nil
		}
		rules := dqtemplate.ToDeployedRules(deployments)
		if len(rules) > 0 && mode == DeployedRulesRefuse {
			return refuseDeployed(template, rules), nil
		}
		if !input.Confirm {
			return preview(template, rules, mode), nil
		}
		return deleteTemplate(ctx, collibraClient, template, rules, mode), nil
	}
}

func deployedRulesMode(name, deployedRules string) (string, *Output) {
	if name == "" {
		return "", invalid("name is required — the name of the custom template to delete.")
	}
	mode := strings.ToLower(strings.TrimSpace(deployedRules))
	switch mode {
	case "":
		return DeployedRulesRefuse, nil
	case DeployedRulesRefuse, DeployedRulesDelete, DeployedRulesKeep:
		return mode, nil
	}
	return "", invalid(fmt.Sprintf("deployedRules %q is invalid. Use 'refuse' (default: delete nothing while rules are deployed), 'delete' (delete the rules and their history too) or 'keep' (keep the rules as standalone rules).", deployedRules))
}

func toTemplate(t *clients.DQRuleTemplate) *Template {
	return &Template{ID: t.ID, Name: t.Name, Description: t.Description, SQL: t.SQL, Dimensions: t.Dimensions}
}

func refuseDeployed(template *Template, rules []dqtemplate.DeployedRule) Output {
	return Output{
		Status:            StatusRefused,
		Message:           fmt.Sprintf("Rule template %q has %d deployed rule(s), so nothing was deleted.", template.Name, len(rules)),
		Template:          template,
		DeployedRuleCount: len(rules),
		Rules:             fates(rules, ""),
		Guidance:          "Ask the user what should happen to these rules, then call again with deployedRules='keep' (they stay as standalone rules) or deployedRules='delete' (they are deleted with their run history).",
	}
}

func preview(template *Template, rules []dqtemplate.DeployedRule, mode string) Output {
	fate := plannedFate(mode)
	return Output{
		Status: StatusPreview,
		Message: fmt.Sprintf("Ready to delete rule template %q; %d deployed rule(s) will be %s. Nothing has been deleted yet.",
			template.Name, len(rules), fateDescription(fate)),
		Template:          template,
		DeployedRuleCount: len(rules),
		Rules:             fates(rules, fate),
		Warnings:          warnings(mode, len(rules)),
		Guidance:          "Show the user the rules and warnings, then call again with the same inputs and confirm=true.",
	}
}

func plannedFate(mode string) string {
	if mode == DeployedRulesKeep {
		return FateStandalone
	}
	return FateDeleted
}

func fateDescription(fate string) string {
	if fate == FateStandalone {
		return "kept as standalone rules"
	}
	return "deleted with their run history"
}

func warnings(mode string, deployed int) []string {
	list := []string{"Deleting the template cannot be undone."}
	if deployed == 0 {
		return list
	}
	if mode == DeployedRulesKeep {
		return append(list, "Each deployed rule becomes a standalone rule; it cannot be linked back to a template.")
	}
	return append(list, "Every deployed rule is deleted together with its run history.")
}

func fates(rules []dqtemplate.DeployedRule, fate string) []RuleFate {
	list := make([]RuleFate, 0, len(rules))
	for _, rule := range rules {
		list = append(list, RuleFate{JobName: rule.JobName, RuleName: rule.RuleName, ColumnName: rule.ColumnName, Fate: fate})
	}
	return list
}

// deleteTemplate carries out a confirmed delete. With 'keep' every rule is
// detached first, and the template is only deleted when all detaches succeed:
// deleting it with a rule still linked would leave that rule's fate to the
// service.
func deleteTemplate(ctx context.Context, collibraClient *http.Client, template *Template, rules []dqtemplate.DeployedRule, mode string) Output {
	results := fates(rules, plannedFate(mode))
	if mode == DeployedRulesKeep {
		if failed := detachAll(ctx, collibraClient, template.Name, results); failed > 0 {
			return Output{
				Status:            StatusPartial,
				Message:           fmt.Sprintf("%d of %d deployed rule(s) could not be detached, so rule template %q was NOT deleted.", failed, len(results), template.Name),
				Template:          template,
				DeployedRuleCount: len(rules),
				Rules:             results,
				Guidance:          "Rules reported 'standalone' are now unlinked and stay that way. Resolve the reasons given, then call again to finish.",
			}
		}
	}

	if err := clients.DeleteDQRuleTemplate(ctx, collibraClient, template.Name, mode == DeployedRulesDelete); err != nil {
		out := downstreamError(err, "deleting the template", true)
		out.Template = template
		out.DeployedRuleCount = len(rules)
		if mode == DeployedRulesKeep {
			out.Rules = results
		}
		return *out
	}
	return Output{
		Status:            StatusSuccess,
		Message:           fmt.Sprintf("Deleted rule template %q; %d deployed rule(s) %s.", template.Name, len(rules), fateDescription(plannedFate(mode))),
		Template:          template,
		DeployedRuleCount: len(rules),
		Rules:             results,
		TemplateDeleted:   true,
	}
}

// detachAll unlinks every rule, recording failures in place, and returns how
// many failed. A rule the service reports as already unlinked does not block
// the delete: the template no longer reaches it.
func detachAll(ctx context.Context, collibraClient *http.Client, name string, results []RuleFate) int {
	failed := 0
	for i := range results {
		err := clients.DetachDQRuleFromTemplate(ctx, collibraClient, name, results[i].JobName, results[i].RuleName)
		switch {
		case err == nil:
		case errors.Is(err, clients.ErrDQRuleNotFromTemplate):
			results[i].Fate = FateUnlinked
			results[i].Reason = "the data quality service reports the rule is no longer linked to this template"
		default:
			failed++
			results[i].Fate = FateNotDone
			results[i].Reason = dqtemplate.SafeErr(err)
		}
	}
	return failed
}

func invalid(message string) *Output {
	return &Output{
		Status:   StatusValidationError,
		Message:  message,
		Guidance: "Correct the input and call again. Nothing was deleted.",
	}
}

func downstreamError(err error, action string, writeInFlight bool) *Output {
	return &Output{
		Status:   StatusError,
		Message:  fmt.Sprintf("Failed while %s: %s", action, dqtemplate.SafeErr(err)),
		Guidance: dqtemplate.ServiceGuidance(err, writeInFlight),
	}
}
