// Package get_dq_rule_template implements the get_dq_rule_template MCP tool: it
// reads a single data quality rule template by name and, on request, the rules
// deployed from it.
package get_dq_rule_template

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

// OutputStatus is the overall outcome of a get_dq_rule_template call.
type OutputStatus string

const (
	// StatusSuccess means the template was found and returned.
	StatusSuccess OutputStatus = "success"
	// StatusValidationError means the inputs failed validation before any read.
	StatusValidationError OutputStatus = "validation_error"
	// StatusError means the template could not be read due to a downstream error.
	StatusError OutputStatus = "error"
)

// Deployed-rule page bounds. The deployments endpoint takes no paging
// parameters, so the tool pages the full list itself.
const (
	defaultDeploymentLimit = 25
	maxDeploymentLimit     = 1000
)

// Input is the tool's typed input.
type Input struct {
	RuleTemplateName   string `json:"ruleTemplateName" jsonschema:"Required. Name of the rule template (from list_data_quality_rule_templates)."`
	IncludeDeployments bool   `json:"includeDeployments,omitempty" jsonschema:"Optional. Set true to also return the rules deployed from this template (which job, rule and column, and each rule's last run status). Defaults to false: only the template definition is returned."`
	DeploymentFilter   string `json:"deploymentFilter,omitempty" jsonschema:"Optional, used with includeDeployments. Case-insensitive text matched against each deployed rule's name and its job name, e.g. 'marketing' to see only the rules on marketing jobs."`
	Limit              int    `json:"limit,omitempty" jsonschema:"Optional, used with includeDeployments. Maximum number of deployed rules to return, 1-1000. Defaults to 25. The total is always reported, so raise this or set deploymentFilter to see the rest."`
}

// Template is the returned template definition.
type Template struct {
	ID                string   `json:"id"`
	Name              string   `json:"ruleTemplateName"`
	Description       string   `json:"description,omitempty"`
	SQL               string   `json:"sql,omitempty"`
	Dialect           string   `json:"dialect,omitempty"`
	Dimensions        []string `json:"dimensions,omitempty"`
	Tolerance         *int     `json:"tolerance,omitempty" jsonschema:"Legacy default tolerance: the number of failing records allowed before a deployed rule fails — a count, not a percentage. See tolerancePercent for the percentage the template tools set."`
	IsSystem          bool     `json:"isSystem"`
	DeployedRuleCount int64    `json:"deployedRuleCount"`
	TolerancePercent  *float64 `json:"tolerancePercent,omitempty" jsonschema:"Default tolerance as a percentage of failing records allowed before a deployed rule fails, when the template sets one."`
	Weight            *int     `json:"weight,omitempty" jsonschema:"Weight each deployed rule carries in the job's weighted data quality score, when the template sets one."`
}

// Deployments is one page of the rules deployed from the template.
type Deployments struct {
	Rules    []dqtemplate.DeployedRule `json:"rules" jsonschema:"The deployed rules on this page; an empty list when none are deployed (or none match deploymentFilter)."`
	Total    int                       `json:"total" jsonschema:"How many deployed rules match deploymentFilter (all deployed rules when no filter is set)."`
	Returned int                       `json:"returned" jsonschema:"How many rules this page carries."`
	More     string                    `json:"more,omitempty" jsonschema:"Present when rules were left out: how to see the rest or narrow the list. Offer this to the user."`
}

// Output is the typed response.
type Output struct {
	Status      OutputStatus `json:"status" jsonschema:"'success' when the template was found; 'validation_error' for bad inputs; 'error' for downstream DQ failures."`
	Message     string       `json:"message" jsonschema:"Human-readable summary."`
	Template    *Template    `json:"template,omitempty" jsonschema:"The template definition, on success."`
	Deployments *Deployments `json:"deployments,omitempty" jsonschema:"The rules deployed from the template, when includeDeployments was set and they could be read."`
}

// NewTool returns the registered tool.
func NewTool(collibraClient *http.Client) *chip.Tool[Input, Output] {
	return &chip.Tool[Input, Output]{
		Name:  "get_data_quality_rule_template",
		Title: "Get Data Quality Rule Template",
		Description: "Read a single data quality rule template by name — its parameterized SQL, dimensions (data-quality categories such as Accuracy or Completeness), " +
			"default tolerance — tolerance is the older count of failing records allowed before a rule fails (a count, not a percentage), tolerancePercent the percentage of failing records allowed, which is what create_data_quality_rule_template and edit_data_quality_rule_template set — whether it is built-in (system) vs custom, and how many rules have been deployed from it. " +
			"A rule template is a reusable SQL check that is deployed as concrete rules (Collibra calls them 'monitors') on data quality jobs (a job, also called a 'dataset', is a saved check on one database table). " +
			"Set includeDeployments=true to also list the deployed rules — job, rule and column, plus each rule's last run status — with the total; the list is capped by limit (default 25) and can be narrowed by deploymentFilter (matches the rule or job name). " +
			"Use it before changing or retiring a template, to see which rules the change would reach. To browse or search templates use list_data_quality_rule_templates instead. Read-only. " +
			"Example user questions: \"What does valid_email check, and which rules use it?\"; \"Which jobs is the not_null template deployed on?\"; \"Show me the marketing rules built from valid_email.\"",
		Handler:     handler(collibraClient),
		Permissions: []string{},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: chip.Ptr(false), IdempotentHint: true, OpenWorldHint: chip.Ptr(false)},
	}
}

func handler(collibraClient *http.Client) chip.ToolHandlerFunc[Input, Output] {
	return func(ctx context.Context, input Input) (Output, error) {
		name := strings.TrimSpace(input.RuleTemplateName)
		if name == "" {
			return Output{Status: StatusValidationError, Message: "ruleTemplateName is required."}, nil
		}
		limit, out := deploymentLimit(input.Limit)
		if out != nil {
			return *out, nil
		}

		t, closest, err := dqtemplate.FindTemplate(ctx, collibraClient, name)
		if err != nil {
			return Output{Status: StatusError, Message: fmt.Sprintf("Could not read template: %v", err)}, nil
		}
		if t == nil {
			return Output{Status: StatusError, Message: dqtemplate.NotFoundMessage(name, closest)}, nil
		}

		out = &Output{
			Status:   StatusSuccess,
			Message:  fmt.Sprintf("Found template %q.", t.Name),
			Template: toTemplate(t),
		}
		if input.IncludeDeployments {
			addDeployments(ctx, collibraClient, out, t.Name, strings.TrimSpace(input.DeploymentFilter), limit)
		}
		return *out, nil
	}
}

func deploymentLimit(limit int) (int, *Output) {
	if limit == 0 {
		return defaultDeploymentLimit, nil
	}
	if limit < 1 || limit > maxDeploymentLimit {
		return 0, &Output{Status: StatusValidationError, Message: fmt.Sprintf("limit must be between 1 and %d (default %d).", maxDeploymentLimit, defaultDeploymentLimit)}
	}
	return limit, nil
}

func toTemplate(t *clients.DQRuleTemplate) *Template {
	return &Template{
		ID:                t.ID,
		Name:              t.Name,
		Description:       t.Description,
		SQL:               t.SQL,
		Dialect:           t.Dialect,
		Dimensions:        t.Dimensions,
		Tolerance:         t.Tolerance,
		IsSystem:          t.IsSystem,
		DeployedRuleCount: t.DeployedRuleCount,
		TolerancePercent:  t.TolerancePercent,
		Weight:            t.Weight,
	}
}

// addDeployments attaches one page of the template's deployed rules. A failure
// to read them does not hide the template that was already found; it is
// reported in the message instead.
func addDeployments(ctx context.Context, collibraClient *http.Client, out *Output, name, filter string, limit int) {
	deployments, err := clients.ListDQRuleTemplateDeployments(ctx, collibraClient, name)
	if err != nil {
		out.Message += fmt.Sprintf(" Its deployed rules could not be read: %s", dqtemplate.SafeErr(err))
		return
	}
	rules := matching(dqtemplate.ToDeployedRules(deployments), filter)
	page := &Deployments{Rules: rules[:min(limit, len(rules))], Total: len(rules)}
	page.Returned = len(page.Rules)
	if page.Total > page.Returned {
		page.More = fmt.Sprintf("Showing %d of %d deployed rules. Offer to show the rest (call again with a larger limit, up to %d) or to narrow the list with deploymentFilter (matches the rule or job name).",
			page.Returned, page.Total, maxDeploymentLimit)
	}
	out.Deployments = page
	out.Message += fmt.Sprintf(" %d deployed rule(s)%s; returning %d.", page.Total, filterNote(filter), page.Returned)
}

func matching(rules []dqtemplate.DeployedRule, filter string) []dqtemplate.DeployedRule {
	if filter == "" {
		return rules
	}
	needle := strings.ToLower(filter)
	matched := make([]dqtemplate.DeployedRule, 0, len(rules))
	for _, rule := range rules {
		if strings.Contains(strings.ToLower(rule.RuleName), needle) || strings.Contains(strings.ToLower(rule.JobName), needle) {
			matched = append(matched, rule)
		}
	}
	return matched
}

func filterNote(filter string) string {
	if filter == "" {
		return ""
	}
	return fmt.Sprintf(" match %q", filter)
}
