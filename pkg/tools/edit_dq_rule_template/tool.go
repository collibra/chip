// Package edit_dq_rule_template implements the edit_data_quality_rule_template
// MCP tool: it changes a custom rule template and reports which deployed rules
// the change reaches.
//
// The public API's update is a PUT (full replacement), so the partial edit is
// built here: the tool reads the template and overlays only the supplied fields.
// The API also applies every update to all rules deployed from the template in
// one transaction, with no way to opt out, so the preview lists those rules.
package edit_dq_rule_template

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/collibra/chip/pkg/chip"
	"github.com/collibra/chip/pkg/clients"
	"github.com/collibra/chip/pkg/tools/dqtemplate"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// OutputStatus is the overall outcome of an edit_data_quality_rule_template call.
type OutputStatus string

const (
	// StatusSuccess means the template was updated and every deployed rule took
	// the change.
	StatusSuccess OutputStatus = "success"
	// StatusPartial means the template was updated but some deployed rules were
	// skipped.
	StatusPartial OutputStatus = "partial"
	// StatusPreview means confirm was not set: nothing was written.
	StatusPreview OutputStatus = "preview"
	// StatusRefused means the edit is not allowed as asked — unknown template,
	// built-in template, a taken newName, an unknown business rule, or a
	// definition the data quality service rejected. Nothing was written.
	StatusRefused OutputStatus = "refused"
	// StatusValidationError means the inputs failed validation before any call.
	StatusValidationError OutputStatus = "validation_error"
	// StatusError means the edit failed due to a downstream error.
	StatusError OutputStatus = "error"
)

// Per-rule outcomes of a confirmed edit.
const (
	OutcomeUpdated = "updated"
	OutcomeSkipped = "skipped"
)

// Limits enforced by the public rule template API.
const (
	maxNameLength        = 255
	maxDescriptionLength = 1000
	maxSQLLength         = 10000
	maxDimensions        = 20
	maxBusinessRules     = 100
)

// Input is the tool's typed input. Every field except name and confirm is
// optional: omit one to keep that part of the template unchanged.
type Input struct {
	Name             string   `json:"name" jsonschema:"Required. Current name of the custom rule template to change, e.g. 'valid_email'."`
	SQL              string   `json:"sql,omitempty" jsonschema:"Optional. Replacement parameterized SQL, up to 10000 characters, using {{dq-jobname}} for the job's table and {{column}} for the column being checked. Omit to keep the current SQL."`
	Dialect          string   `json:"dialect,omitempty" jsonschema:"Optional. Replacement SQL dialect: 'snowflake', 'bigquery', 'oracle', 'sqlserver', 'spark', 'redshift', 'databricks', 'sap', 'athena' or 'trino'. Omit to keep the current one."`
	Dimensions       []string `json:"dimensions,omitempty" jsonschema:"Optional. Replacement list of data quality dimensions (categories such as Validity or Completeness), 1-20 entries. REPLACES the current list. Omit to keep it."`
	TolerancePercent *float64 `json:"tolerancePercent,omitempty" jsonschema:"Optional. New percentage (0-100) of failing records a deployed rule allows before it is considered failed, e.g. 2 for 2%. Omit to keep the current value."`
	Weight           *int     `json:"weight,omitempty" jsonschema:"Optional. New weight (0 or greater) of each deployed rule in its job's weighted data quality score. WARNING: overwrites the weight on every deployed rule and recalculates their past weighted scores. Omit to keep the current weight."`
	BusinessRules    []string `json:"businessRules,omitempty" jsonschema:"Optional, up to 100. Replacement list of Business Rule assets the template implements, by exact name or UUID. REPLACES the current links. Omit to keep them."`
	Description      string   `json:"description,omitempty" jsonschema:"Optional. Replacement description, up to 1000 characters. Omit to keep the current one."`
	NewName          string   `json:"newName,omitempty" jsonschema:"Optional. Rename the template to this name, which must not be in use. Omit to keep the name."`
	Confirm          bool     `json:"confirm,omitempty" jsonschema:"Safety checkpoint. false (default) returns a PREVIEW of the changed template and the deployed rules that will change, and writes NOTHING. Set true to apply the edit after the user has approved the preview."`
}

// TemplateDefinition is the complete template that will be, or was, written.
type TemplateDefinition struct {
	Name                 string   `json:"name"`
	Description          string   `json:"description"`
	SQL                  string   `json:"sql"`
	Dialect              string   `json:"dialect"`
	Dimensions           []string `json:"dimensions"`
	TolerancePercent     *float64 `json:"tolerancePercent,omitempty"`
	Weight               *int     `json:"weight,omitempty"`
	BusinessRuleAssetIDs []string `json:"businessRuleAssetIds,omitempty" jsonschema:"UUIDs of the linked Business Rule assets."`
}

// Preview is the edited template plus the rules the edit will reach.
type Preview struct {
	Template          TemplateDefinition        `json:"template" jsonschema:"The complete template as it would be stored after the edit."`
	ChangedFields     []string                  `json:"changedFields" jsonschema:"Fields this edit changes; everything else is kept."`
	AffectedRules     []dqtemplate.DeployedRule `json:"affectedRules" jsonschema:"Every deployed rule that will change. Empty when nothing is deployed from the template."`
	AffectedRuleCount int                       `json:"affectedRuleCount" jsonschema:"How many deployed rules will change."`
	Warnings          []string                  `json:"warnings" jsonschema:"What the user must accept before confirming. Show every warning to the user."`
}

// RuleOutcome is what a confirmed edit did to one deployed rule.
type RuleOutcome struct {
	JobName    string `json:"jobName"`
	RuleName   string `json:"ruleName"`
	ColumnName string `json:"columnName,omitempty"`
	Outcome    string `json:"outcome" jsonschema:"'updated' when the rule took the change; 'skipped' when it did not."`
	Reason     string `json:"reason,omitempty" jsonschema:"Why the rule was skipped, as reported by the data quality service."`
}

// Output is the typed response.
type Output struct {
	Status         OutputStatus        `json:"status" jsonschema:"'preview' (nothing written); 'success' (template and every deployed rule updated); 'partial' (template updated, some rules skipped); 'refused' (nothing written, see message); 'validation_error'; 'error'."`
	Message        string              `json:"message" jsonschema:"Human-readable summary."`
	Preview        *Preview            `json:"preview,omitempty" jsonschema:"The edited template and the deployed rules that will change, when confirm=false."`
	Template       *TemplateDefinition `json:"template,omitempty" jsonschema:"The template as stored after the edit."`
	Rules          []RuleOutcome       `json:"rules,omitempty" jsonschema:"One entry per deployed rule with 'updated' or 'skipped', after a confirmed edit."`
	Updated        int                 `json:"updated,omitempty" jsonschema:"Number of deployed rules updated."`
	Skipped        int                 `json:"skipped,omitempty" jsonschema:"Number of deployed rules skipped."`
	ClosestMatches []string            `json:"closestMatches,omitempty" jsonschema:"Existing template names closest to an unknown name."`
	Guidance       string              `json:"guidance,omitempty" jsonschema:"What to do next."`
}

// NewTool returns the registered tool.
func NewTool(collibraClient *http.Client) *chip.Tool[Input, Output] {
	return &chip.Tool[Input, Output]{
		Name:  "edit_data_quality_rule_template",
		Title: "Edit Data Quality Rule Template",
		Description: "Change a custom data quality rule template — a reusable SQL check, with {{dq-jobname}} for the job's table and {{column}} for the column, that is deployed as concrete rules (Collibra calls them 'monitors') " +
			"on data quality jobs (a job, also called a 'dataset', is a saved check on ONE database table). Partial edit: supply name plus only the fields to change (sql, dialect, dimensions, tolerancePercent, weight, businessRules, description, newName); everything else is kept. " +
			"WARNING: every rule deployed from the template changes. The data quality service applies the update to all deployed rules in one transaction and has no option to leave them untouched (no cascade=false). " +
			"A weight change overwrites the weight on each deployed rule and recalculates their past weighted scores. To keep a rule out of the change, first unlink it with remove_data_quality_rule_template_link. " +
			"Built around a confirm checkpoint: confirm=false (default) writes nothing and returns a preview of the changed template, the deployed rules that will change and how many, and the warnings; confirm=true applies the edit and reports 'updated' or 'skipped' (with the reason) for each deployed rule. " +
			"Refuses, writing nothing: an unknown template (with the closest names), a built-in (system) template (create a custom copy with create_data_quality_rule_template instead), or a newName already in use. " +
			"To create a template use create_data_quality_rule_template; to retire one use delete_data_quality_rule_template. Requires permission to manage rule templates. " +
			"Example user requests: \"Change the valid_email template's tolerance to 2%.\"; \"Loosen the valid_email regex. Which rules will that affect?\"; \"Rename not_negative to non_negative_amount.\"",
		Handler:     handler(collibraClient),
		Permissions: []string{},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: chip.Ptr(true), IdempotentHint: true, OpenWorldHint: chip.Ptr(false)},
	}
}

func handler(collibraClient *http.Client) chip.ToolHandlerFunc[Input, Output] {
	return func(ctx context.Context, input Input) (Output, error) {
		name := strings.TrimSpace(input.Name)
		if name == "" {
			return *invalid("name is required — the current name of the template to change."), nil
		}
		if out := validateChanges(input); out != nil {
			return *out, nil
		}

		stored, out := editableTemplate(ctx, collibraClient, name)
		if out != nil {
			return *out, nil
		}
		if out := refuseTakenNewName(ctx, collibraClient, stored.Name, strings.TrimSpace(input.NewName)); out != nil {
			return *out, nil
		}
		merged, changed, out := merge(ctx, collibraClient, input, stored)
		if out != nil {
			return *out, nil
		}
		if len(changed) == 0 {
			return *invalid(fmt.Sprintf("No changes were supplied for rule template %q: every supplied value equals the current one.", stored.Name)), nil
		}

		deployments, err := clients.ListDQRuleTemplateDeployments(ctx, collibraClient, stored.Name)
		if err != nil {
			return *downstreamError(err, "reading the template's deployed rules", false), nil
		}
		affected := dqtemplate.ToDeployedRules(deployments)

		if !input.Confirm {
			return preview(stored.Name, merged, changed, affected), nil
		}
		return apply(ctx, collibraClient, stored.Name, merged, affected), nil
	}
}

// validateChanges enforces the API's field limits on whatever was supplied.
func validateChanges(input Input) *Output {
	switch {
	case len(strings.TrimSpace(input.SQL)) > maxSQLLength:
		return invalid(fmt.Sprintf("sql is %d characters; the maximum is %d.", len(strings.TrimSpace(input.SQL)), maxSQLLength))
	case len(strings.TrimSpace(input.Description)) > maxDescriptionLength:
		return invalid(fmt.Sprintf("description is %d characters; the maximum is %d.", len(strings.TrimSpace(input.Description)), maxDescriptionLength))
	case len(strings.TrimSpace(input.NewName)) > maxNameLength:
		return invalid(fmt.Sprintf("newName is %d characters; the maximum is %d.", len(strings.TrimSpace(input.NewName)), maxNameLength))
	case len(input.Dimensions) > maxDimensions:
		return invalid(fmt.Sprintf("dimensions has %d entries; the maximum is %d.", len(input.Dimensions), maxDimensions))
	case input.TolerancePercent != nil && (*input.TolerancePercent < 0 || *input.TolerancePercent > 100):
		return invalid(fmt.Sprintf("tolerancePercent is %v; it must be a percentage between 0 and 100, e.g. 2 for 2%%.", *input.TolerancePercent))
	case input.Weight != nil && *input.Weight < 0:
		return invalid(fmt.Sprintf("weight is %d; it must be 0 or greater.", *input.Weight))
	case len(input.BusinessRules) > maxBusinessRules:
		return invalid(fmt.Sprintf("businessRules has %d entries; the maximum is %d.", len(input.BusinessRules), maxBusinessRules))
	}
	return nil
}

// editableTemplate reads the template and refuses an unknown or built-in one.
func editableTemplate(ctx context.Context, collibraClient *http.Client, name string) (*clients.DQRuleTemplate, *Output) {
	stored, closest, err := dqtemplate.FindTemplate(ctx, collibraClient, name)
	if err != nil {
		return nil, downstreamError(err, "reading the template", false)
	}
	if stored == nil {
		return nil, &Output{
			Status:         StatusRefused,
			Message:        dqtemplate.NotFoundMessage(name, closest) + " Nothing was changed.",
			ClosestMatches: closest,
			Guidance:       "Confirm with the user which template they mean and call again with that name.",
		}
	}
	if stored.IsSystem {
		return nil, &Output{
			Status:   StatusRefused,
			Message:  fmt.Sprintf("Rule template %q is built-in (system) and cannot be changed. Nothing was changed.", stored.Name),
			Guidance: fmt.Sprintf("Suggest a custom copy: create_data_quality_rule_template with a new name such as %q and the changed definition, then deploy that copy.", stored.Name+"_custom"),
		}
	}
	return stored, nil
}

// refuseTakenNewName refuses a rename onto a name another template holds.
func refuseTakenNewName(ctx context.Context, collibraClient *http.Client, name, newName string) *Output {
	if newName == "" || newName == name {
		return nil
	}
	existing, err := clients.GetDQRuleTemplate(ctx, collibraClient, newName)
	if errors.Is(err, clients.ErrDQRuleTemplateNotFound) {
		return nil
	}
	if err != nil {
		return downstreamError(err, "checking whether newName is free", false)
	}
	return &Output{
		Status:   StatusRefused,
		Message:  fmt.Sprintf("newName %q is already used by another rule template (id %s). Nothing was changed.", existing.Name, existing.ID),
		Guidance: "Choose a different newName.",
	}
}

// merge overlays the supplied fields onto the stored template, returning the
// complete payload to PUT and the names of the fields that change.
func merge(ctx context.Context, collibraClient *http.Client, input Input, stored *clients.DQRuleTemplate) (*TemplateDefinition, []string, *Output) {
	merged := &TemplateDefinition{
		Name:                 stored.Name,
		Description:          stored.Description,
		SQL:                  stored.SQL,
		Dialect:              stored.Dialect,
		Dimensions:           stored.Dimensions,
		TolerancePercent:     stored.TolerancePercent,
		Weight:               stored.Weight,
		BusinessRuleAssetIDs: stored.BusinessRuleAssetIDs,
	}
	var changed []string
	overlay := func(field string, target *string, value string) {
		if value = strings.TrimSpace(value); value != "" && value != *target {
			*target = value
			changed = append(changed, field)
		}
	}
	overlay("name", &merged.Name, input.NewName)
	overlay("sql", &merged.SQL, input.SQL)
	overlay("dialect", &merged.Dialect, input.Dialect)
	overlay("description", &merged.Description, input.Description)

	if input.TolerancePercent != nil && (stored.TolerancePercent == nil || *input.TolerancePercent != *stored.TolerancePercent) {
		merged.TolerancePercent = input.TolerancePercent
		changed = append(changed, "tolerancePercent")
	}
	if input.Weight != nil && (stored.Weight == nil || *input.Weight != *stored.Weight) {
		merged.Weight = input.Weight
		changed = append(changed, "weight")
	}
	if dimensions := cleanStrings(input.Dimensions); len(dimensions) > 0 && !slices.Equal(dimensions, stored.Dimensions) {
		merged.Dimensions = dimensions
		changed = append(changed, "dimensions")
	}
	if len(cleanStrings(input.BusinessRules)) > 0 {
		ids, out := resolveBusinessRules(ctx, collibraClient, input.BusinessRules)
		if out != nil {
			return nil, nil, out
		}
		if !slices.Equal(ids, stored.BusinessRuleAssetIDs) {
			merged.BusinessRuleAssetIDs = ids
			changed = append(changed, "businessRules")
		}
	}

	// The PUT requires these, so a template stored without one cannot be
	// edited until the caller supplies it.
	if merged.Description == "" {
		return nil, nil, invalid("this template has no stored description and the data quality service requires one — supply description.")
	}
	if len(merged.Dimensions) == 0 {
		return nil, nil, invalid("this template has no stored dimensions and the data quality service requires at least one — supply dimensions.")
	}
	// The template reads back a count tolerance but no tolerancePercent. The
	// PUT is a full replacement that carries only tolerancePercent, so sending
	// it without one could clear the tolerance on every deployed rule.
	if stored.Tolerance != nil && stored.TolerancePercent == nil && input.TolerancePercent == nil {
		return nil, nil, invalid(fmt.Sprintf("this template stores its tolerance as a count (%d failing records) with no tolerancePercent, and the edit sends only tolerancePercent — supply tolerancePercent explicitly so the tolerance on the deployed rules is not cleared.", *stored.Tolerance))
	}
	return merged, changed, nil
}

func cleanStrings(values []string) []string {
	cleaned := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	return cleaned
}

func resolveBusinessRules(ctx context.Context, collibraClient *http.Client, refs []string) ([]string, *Output) {
	ids, problems, err := clients.ResolveBusinessRuleAssetRefs(ctx, collibraClient, refs)
	if err != nil {
		return nil, downstreamError(err, "looking up the businessRules", false)
	}
	if len(problems) > 0 {
		return nil, &Output{
			Status:   StatusRefused,
			Message:  "Not every business rule could be found: " + strings.Join(problems, "; ") + ". Nothing was changed.",
			Guidance: "Pick one of the closest matches with the user, or remove the entry, and call again.",
		}
	}
	return ids, nil
}

// preview describes the edit and its reach without writing anything.
func preview(name string, merged *TemplateDefinition, changed []string, affected []dqtemplate.DeployedRule) Output {
	return Output{
		Status: StatusPreview,
		Message: fmt.Sprintf("Ready to change rule template %q (%s). %d deployed rule(s) will change. Nothing has been changed yet.",
			name, strings.Join(changed, ", "), len(affected)),
		Preview: &Preview{
			Template:          *merged,
			ChangedFields:     changed,
			AffectedRules:     affected,
			AffectedRuleCount: len(affected),
			Warnings:          append(warnings(changed, len(affected)), unreadFieldWarnings(merged)...),
		},
		Guidance: "Show the user the affected rules and every warning. To keep a rule out of the change, unlink it first with remove_data_quality_rule_template_link. Then call again with the same inputs and confirm=true.",
	}
}

func warnings(changed []string, affected int) []string {
	list := []string{fmt.Sprintf(
		"Every rule deployed from this template changes (%d now). The data quality service applies the update to all of them in one transaction; there is no way to leave some untouched except unlinking them first with remove_data_quality_rule_template_link.",
		affected)}
	if slices.Contains(changed, "weight") {
		list = append(list, "The weight change overwrites the weight on each deployed rule and recalculates their past weighted scores.")
	}
	if slices.Contains(changed, "name") {
		list = append(list, "The template is renamed: later calls must use the new name.")
	}
	return list
}

// unreadFieldWarnings flags optional fields the template read back without. The
// PUT is a full replacement, so it sends none for them and the service default
// applies to the template and every deployed rule.
func unreadFieldWarnings(merged *TemplateDefinition) []string {
	var list []string
	if merged.Weight == nil {
		list = append(list, "The template as read has no weight and none was supplied, so the edit sends none and the service's default weight applies to every deployed rule. Supply weight to set it explicitly.")
	}
	if merged.BusinessRuleAssetIDs == nil {
		list = append(list, "The template as read has no Business Rule links and none were supplied, so the edit sends none. Supply businessRules if the template should stay linked.")
	}
	return list
}

// apply sends the PUT and reports what happened to each deployed rule.
func apply(ctx context.Context, collibraClient *http.Client, name string, merged *TemplateDefinition, affected []dqtemplate.DeployedRule) Output {
	result, err := clients.UpdateDQRuleTemplate(ctx, collibraClient, name, clients.DQRuleTemplateWriteRequest{
		Name:                 merged.Name,
		Description:          merged.Description,
		SQL:                  merged.SQL,
		Dialect:              merged.Dialect,
		Dimensions:           merged.Dimensions,
		TolerancePercent:     merged.TolerancePercent,
		Weight:               merged.Weight,
		BusinessRuleAssetIDs: merged.BusinessRuleAssetIDs,
	})
	if errors.Is(err, clients.ErrDQRuleTemplateRejected) {
		return Output{
			Status:   StatusRefused,
			Message:  fmt.Sprintf("The data quality service rejected the edit of %q, so nothing was changed: %s", name, dqtemplate.SafeErr(err)),
			Guidance: "Most often the SQL fails validation or cannot be translated. Correct it as the message says and call again.",
		}
	}
	if err != nil {
		return *downstreamError(err, "updating the template", true)
	}

	rules := outcomes(result.Deployments, affected)
	out := Output{
		Status: StatusSuccess,
		Template: &TemplateDefinition{
			Name:                 result.RuleTemplate.Name,
			Description:          result.RuleTemplate.Description,
			SQL:                  result.RuleTemplate.SQL,
			Dialect:              result.RuleTemplate.Dialect,
			Dimensions:           result.RuleTemplate.Dimensions,
			TolerancePercent:     result.RuleTemplate.TolerancePercent,
			Weight:               result.RuleTemplate.Weight,
			BusinessRuleAssetIDs: result.RuleTemplate.BusinessRuleAssetIDs,
		},
		Rules: rules,
	}
	for _, rule := range rules {
		if rule.Outcome == OutcomeSkipped {
			out.Skipped++
			continue
		}
		out.Updated++
	}
	out.Message = fmt.Sprintf("Updated rule template %q; %d deployed rule(s) updated, %d skipped.", merged.Name, out.Updated, out.Skipped)
	if out.Skipped > 0 {
		out.Status = StatusPartial
		out.Guidance = "The template itself is updated. Each skipped rule carries the service's reason — usually SQL that cannot be translated into that job's dialect."
	}
	return out
}

// outcomes reports every deployed rule: the service's per-rule result where it
// returned one, else 'updated', because the service applies the change to all
// deployed rules in the same transaction as the template.
func outcomes(reported []clients.DQTemplateDeployOutcome, affected []dqtemplate.DeployedRule) []RuleOutcome {
	rules := make([]RuleOutcome, 0, max(len(reported), len(affected)))
	seen := map[string]bool{}
	for _, r := range reported {
		outcome := OutcomeUpdated
		if strings.EqualFold(r.Status, "SKIPPED") || strings.EqualFold(r.Status, "FAILED") {
			outcome = OutcomeSkipped
		}
		seen[r.JobName+"\x00"+r.DeployedRuleName] = true
		rules = append(rules, RuleOutcome{JobName: r.JobName, RuleName: r.DeployedRuleName, ColumnName: r.ColumnName, Outcome: outcome, Reason: r.Reason})
	}
	for _, a := range affected {
		if !seen[a.JobName+"\x00"+a.RuleName] {
			rules = append(rules, RuleOutcome{JobName: a.JobName, RuleName: a.RuleName, ColumnName: a.ColumnName, Outcome: OutcomeUpdated,
				Reason: "no per-rule result was returned; the service updates every deployed rule in the template's transaction"})
		}
	}
	return rules
}

func invalid(message string) *Output {
	return &Output{
		Status:   StatusValidationError,
		Message:  message,
		Guidance: "Correct the input and call again. Nothing was changed.",
	}
}

func downstreamError(err error, action string, writeInFlight bool) *Output {
	return &Output{
		Status:   StatusError,
		Message:  fmt.Sprintf("Failed while %s: %s", action, dqtemplate.SafeErr(err)),
		Guidance: dqtemplate.ServiceGuidance(err, writeInFlight),
	}
}
