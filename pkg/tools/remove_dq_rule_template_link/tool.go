// Package remove_dq_rule_template_link implements the
// remove_data_quality_rule_template_link MCP tool: it stops individual deployed
// rules following their template, keeping each as a standalone rule.
//
// The DQ detach endpoint answers a bare 400 for a rule that is not linked to the
// template, without saying why, so the tool checks every rule against the
// template's deployments before detaching anything.
package remove_dq_rule_template_link

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/collibra/chip/pkg/chip"
	"github.com/collibra/chip/pkg/clients"
	"github.com/collibra/chip/pkg/tools/dqtemplate"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// OutputStatus is the overall outcome of a remove_data_quality_rule_template_link call.
type OutputStatus string

const (
	// StatusSuccess means every rule was unlinked.
	StatusSuccess OutputStatus = "success"
	// StatusPartial means some rules were unlinked and some were not.
	StatusPartial OutputStatus = "partial"
	// StatusPreview means confirm was not set: nothing was written.
	StatusPreview OutputStatus = "preview"
	// StatusRefused means the request names an unknown template, or a rule that
	// is not linked to it or is ambiguous. Nothing was unlinked.
	StatusRefused OutputStatus = "refused"
	// StatusValidationError means the inputs failed validation before any call.
	StatusValidationError OutputStatus = "validation_error"
	// StatusError means a downstream error stopped the call.
	StatusError OutputStatus = "error"
)

// Per-rule outcomes after confirm.
const (
	OutcomeDetached = "detached"
	OutcomeFailed   = "failed"
)

// maxRules caps how many rules one call unlinks.
const maxRules = 100

// RuleRef names one deployed rule. The data quality API has no rule id.
type RuleRef struct {
	RuleName string `json:"ruleName" jsonschema:"Required. Name of the deployed rule, e.g. 'valid_email_subscriber_email'."`
	JobName  string `json:"jobName,omitempty" jsonschema:"Optional. The data quality job (a saved check on one database table, also called a 'dataset') the rule runs on, e.g. 'marketing_subscribers'. Required only when rules with this name exist on several jobs."`
}

// Input is the tool's typed input.
type Input struct {
	TemplateName string    `json:"templateName" jsonschema:"Required. Name of the rule template the rules currently follow, e.g. 'valid_email'."`
	Rules        []RuleRef `json:"rules" jsonschema:"Required, 1-100. The deployed rules to unlink from the template."`
	Confirm      bool      `json:"confirm,omitempty" jsonschema:"Safety checkpoint. false (default) returns a PREVIEW of each rule's current definition and unlinks NOTHING. Set true to unlink after the user has approved; this cannot be undone."`
}

// RuleDefinition is a rule's definition as read from its job.
type RuleDefinition struct {
	SQL          string   `json:"sql,omitempty" jsonschema:"The rule's SQL."`
	FilterQuery  string   `json:"filterQuery,omitempty"`
	ColumnName   string   `json:"columnName,omitempty"`
	Description  string   `json:"description,omitempty"`
	Dimensions   []string `json:"dimensions,omitempty"`
	Tolerance    int      `json:"tolerance" jsonschema:"Failing records allowed before the rule fails, as stored on the rule."`
	IsActive     bool     `json:"isActive"`
	IsSuppressed bool     `json:"isSuppressed"`
}

// RuleResult is one rule with its definition and, after confirm, its outcome.
type RuleResult struct {
	JobName    string          `json:"jobName"`
	RuleName   string          `json:"ruleName"`
	Definition *RuleDefinition `json:"definition,omitempty" jsonschema:"Preview: the rule's current definition. After confirm: its standalone definition read back from the data quality service."`
	Outcome    string          `json:"outcome,omitempty" jsonschema:"After confirm: 'detached' (now a standalone rule) or 'failed' (unchanged, see reason)."`
	Reason     string          `json:"reason,omitempty" jsonschema:"Why the rule failed, or why its definition could not be read."`
}

// Output is the typed response.
type Output struct {
	Status         OutputStatus `json:"status" jsonschema:"'preview' (nothing unlinked); 'success' (every rule unlinked); 'partial' (some unlinked); 'refused' (nothing unlinked, see problems); 'validation_error'; 'error'."`
	Message        string       `json:"message" jsonschema:"Human-readable summary."`
	Rules          []RuleResult `json:"rules,omitempty" jsonschema:"Each requested rule with its definition and outcome."`
	Problems       []string     `json:"problems,omitempty" jsonschema:"When refused: each rule that is not linked to the template, or is ambiguous, and why."`
	ClosestMatches []string     `json:"closestMatches,omitempty" jsonschema:"Existing template names closest to an unknown templateName."`
	Warnings       []string     `json:"warnings,omitempty" jsonschema:"What the user must accept before confirming."`
	Guidance       string       `json:"guidance,omitempty" jsonschema:"What to do next."`
}

// NewTool returns the registered tool.
func NewTool(collibraClient *http.Client) *chip.Tool[Input, Output] {
	return &chip.Tool[Input, Output]{
		Name:  "remove_data_quality_rule_template_link",
		Title: "Remove Data Quality Rule Template Link",
		Description: "Stop individual data quality rules (checks on a table's data; Collibra calls them 'monitors') following the rule template they were deployed from, keeping each rule exactly as it is now as a standalone rule with its run history. " +
			"A rule template is a reusable SQL check; while linked, every edit or deletion of the template reaches the rule. Unlink a rule before edit_data_quality_rule_template to keep it out of the change, or to protect it before retiring the template. " +
			"Identify each rule by ruleName, plus jobName (the data quality job, also called a 'dataset', a saved check on one database table) when rules with that name exist on several jobs — the API has no rule id. " +
			"WARNING: the link cannot be restored; a standalone rule cannot be re-linked to a template. " +
			"Built around a confirm checkpoint: confirm=false (default) unlinks nothing and previews each rule's current definition; confirm=true unlinks the rules and returns each one's standalone definition as read back from the data quality service. " +
			"Refuses, unlinking nothing, an unknown template (with the closest names) or a rule that is not linked to that template (explaining so). " +
			"To retire the whole template while keeping all its rules, use delete_data_quality_rule_template with deployedRules='keep'. Requires permission to deploy rule templates. " +
			"Example user requests: \"Stop the marketing_subscribers rule following valid_email; keep it as it is.\"; \"Detach these two rules from the not_null template before I change it.\"",
		Handler:     handler(collibraClient),
		Permissions: []string{},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: chip.Ptr(true), IdempotentHint: true, OpenWorldHint: chip.Ptr(false)},
	}
}

func handler(collibraClient *http.Client) chip.ToolHandlerFunc[Input, Output] {
	return func(ctx context.Context, input Input) (Output, error) {
		templateName := strings.TrimSpace(input.TemplateName)
		if out := validate(templateName, input.Rules); out != nil {
			return *out, nil
		}

		template, closest, err := dqtemplate.FindTemplate(ctx, collibraClient, templateName)
		if err != nil {
			return *downstreamError(err, "reading the template"), nil
		}
		if template == nil {
			return Output{
				Status:         StatusRefused,
				Message:        dqtemplate.NotFoundMessage(templateName, closest) + " Nothing was unlinked.",
				ClosestMatches: closest,
				Guidance:       "Confirm with the user which template the rules follow and call again with that name.",
			}, nil
		}

		deployments, err := clients.ListDQRuleTemplateDeployments(ctx, collibraClient, template.Name)
		if err != nil {
			return *downstreamError(err, "reading the template's deployed rules"), nil
		}
		targets, problems := linkedRules(template.Name, input.Rules, dqtemplate.ToDeployedRules(deployments))
		if len(problems) > 0 {
			return Output{
				Status:   StatusRefused,
				Message:  fmt.Sprintf("%d of the requested rule(s) cannot be unlinked from %q, so nothing was unlinked.", len(problems), template.Name),
				Problems: problems,
				Guidance: "Use get_data_quality_rule_template with includeDeployments=true to see the rules linked to this template, then call again with only those.",
			}, nil
		}

		if !input.Confirm {
			return preview(ctx, collibraClient, template.Name, targets), nil
		}
		return detach(ctx, collibraClient, template.Name, targets), nil
	}
}

func validate(templateName string, rules []RuleRef) *Output {
	switch {
	case templateName == "":
		return invalid("templateName is required — the name of the template the rules follow, e.g. 'valid_email'.")
	case len(rules) == 0:
		return invalid("rules is required — at least one {ruleName, jobName} to unlink.")
	case len(rules) > maxRules:
		return invalid(fmt.Sprintf("rules has %d entries; the maximum is %d.", len(rules), maxRules))
	}
	for i, rule := range rules {
		if strings.TrimSpace(rule.RuleName) == "" {
			return invalid(fmt.Sprintf("rules[%d].ruleName is required.", i))
		}
	}
	return nil
}

// linkedRules resolves each requested rule to exactly one deployment of the
// template, or explains why it cannot.
func linkedRules(templateName string, refs []RuleRef, deployed []dqtemplate.DeployedRule) ([]dqtemplate.DeployedRule, []string) {
	var targets []dqtemplate.DeployedRule
	var problems []string
	for _, ref := range refs {
		ruleName, jobName := strings.TrimSpace(ref.RuleName), strings.TrimSpace(ref.JobName)
		var matches []dqtemplate.DeployedRule
		for _, rule := range deployed {
			if strings.EqualFold(rule.RuleName, ruleName) && (jobName == "" || strings.EqualFold(rule.JobName, jobName)) {
				matches = append(matches, rule)
			}
		}
		switch len(matches) {
		case 0:
			problems = append(problems, notLinked(templateName, ruleName, jobName))
		case 1:
			targets = append(targets, matches[0])
		default:
			jobs := make([]string, 0, len(matches))
			for _, m := range matches {
				jobs = append(jobs, m.JobName)
			}
			problems = append(problems, fmt.Sprintf("rule %q is deployed from %q on several jobs (%s); add jobName to say which", ruleName, templateName, dqtemplate.QuoteAll(jobs)))
		}
	}
	return targets, problems
}

func notLinked(templateName, ruleName, jobName string) string {
	where := ""
	if jobName != "" {
		where = fmt.Sprintf(" on job %q", jobName)
	}
	return fmt.Sprintf("rule %q%s is not linked to template %q: it is not among the template's deployed rules (it may already be standalone, follow a different template, or not exist)", ruleName, where, templateName)
}

func preview(ctx context.Context, collibraClient *http.Client, templateName string, targets []dqtemplate.DeployedRule) Output {
	jobs := jobReader{ctx: ctx, client: collibraClient, cache: map[string]*clients.DqJobDefinition{}}
	results := make([]RuleResult, 0, len(targets))
	for _, rule := range targets {
		definition, reason := jobs.definition(rule.JobName, rule.RuleName)
		results = append(results, RuleResult{JobName: rule.JobName, RuleName: rule.RuleName, Definition: definition, Reason: reason})
	}
	return Output{
		Status:   StatusPreview,
		Message:  fmt.Sprintf("Ready to unlink %d rule(s) from template %q; each keeps its current definition as a standalone rule. Nothing has been unlinked yet.", len(results), templateName),
		Rules:    results,
		Warnings: []string{"The link cannot be restored: a standalone rule cannot be linked back to a template, and later changes to the template will no longer reach it."},
		Guidance: "Show the user each rule and the warning, then call again with the same inputs and confirm=true.",
	}
}

// detach unlinks each rule and reads its standalone definition back.
func detach(ctx context.Context, collibraClient *http.Client, templateName string, targets []dqtemplate.DeployedRule) Output {
	results := make([]RuleResult, 0, len(targets))
	var detached []dqtemplate.DeployedRule
	for _, rule := range targets {
		if err := clients.DetachDQRuleFromTemplate(ctx, collibraClient, templateName, rule.JobName, rule.RuleName); err != nil {
			results = append(results, RuleResult{JobName: rule.JobName, RuleName: rule.RuleName, Outcome: OutcomeFailed, Reason: dqtemplate.SafeErr(err)})
			continue
		}
		detached = append(detached, rule)
	}
	// Read back after every detach, so a job carrying several of the rules is
	// read once and reflects all of them.
	jobs := jobReader{ctx: ctx, client: collibraClient, cache: map[string]*clients.DqJobDefinition{}}
	for _, rule := range detached {
		definition, reason := jobs.definition(rule.JobName, rule.RuleName)
		results = append(results, RuleResult{JobName: rule.JobName, RuleName: rule.RuleName, Definition: definition, Outcome: OutcomeDetached, Reason: reason})
	}

	failed := len(targets) - len(detached)
	out := Output{
		Status:  StatusSuccess,
		Message: fmt.Sprintf("Unlinked %d rule(s) from template %q; each is now a standalone rule.", len(detached), templateName),
		Rules:   results,
	}
	if failed > 0 {
		out.Status = StatusPartial
		out.Message = fmt.Sprintf("Unlinked %d of %d rule(s) from template %q; %d failed and still follow it.", len(detached), len(targets), templateName, failed)
		out.Guidance = "Check the reason on each failed rule. The unlinked ones stay standalone."
		if len(detached) == 0 {
			out.Status = StatusError
		}
	}
	return out
}

// jobReader reads rule definitions from their jobs, each job once.
type jobReader struct {
	ctx    context.Context
	client *http.Client
	cache  map[string]*clients.DqJobDefinition
}

// definition returns the named rule's definition on the job, or the reason it
// could not be read.
func (r jobReader) definition(jobName, ruleName string) (*RuleDefinition, string) {
	job, ok := r.cache[jobName]
	if !ok {
		var err error
		job, _, err = clients.GetDqJob(r.ctx, r.client, jobName)
		if err != nil {
			return nil, fmt.Sprintf("could not read job %q: %s", jobName, dqtemplate.SafeErr(err))
		}
		r.cache[jobName] = job
	}
	if job.MonitoringSettings != nil {
		for _, monitor := range job.MonitoringSettings.CustomMonitors {
			if strings.EqualFold(monitor.MonitorName, ruleName) {
				return toDefinition(monitor), ""
			}
		}
	}
	return nil, fmt.Sprintf("job %q returned no rule named %q", jobName, ruleName)
}

func toDefinition(m clients.DqCustomMonitor) *RuleDefinition {
	return &RuleDefinition{
		SQL:          m.CustomQuery,
		FilterQuery:  m.FilterQuery,
		ColumnName:   m.PrimaryColumn,
		Description:  m.Description,
		Dimensions:   m.Dimensions,
		Tolerance:    m.Tolerance,
		IsActive:     m.IsActive,
		IsSuppressed: m.IsSuppressed,
	}
}

func invalid(message string) *Output {
	return &Output{
		Status:   StatusValidationError,
		Message:  message,
		Guidance: "Correct the input and call again. Nothing was unlinked.",
	}
}

func downstreamError(err error, action string) *Output {
	return &Output{
		Status:   StatusError,
		Message:  fmt.Sprintf("Failed while %s: %s. Nothing was unlinked.", action, dqtemplate.SafeErr(err)),
		Guidance: dqtemplate.ServiceGuidance(err, false),
	}
}
