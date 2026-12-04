// Package create_dq_rule_template implements the
// create_data_quality_rule_template MCP tool: it adds a reusable, parameterized
// rule template to the data quality template library.
package create_dq_rule_template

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

// OutputStatus is the overall outcome of a create_data_quality_rule_template call.
type OutputStatus string

const (
	// StatusSuccess means the template was created.
	StatusSuccess OutputStatus = "success"
	// StatusPreview means confirm was not set: the tool echoed the template it
	// would create and wrote nothing.
	StatusPreview OutputStatus = "preview"
	// StatusRefused means the template cannot be created as asked — its name is
	// taken, a business rule could not be found, or the data quality service
	// rejected the definition. Nothing was created.
	StatusRefused OutputStatus = "refused"
	// StatusValidationError means the inputs failed validation before any call.
	StatusValidationError OutputStatus = "validation_error"
	// StatusError means the create failed due to a downstream DQ error.
	StatusError OutputStatus = "error"
)

// Limits enforced by the public rule template API, checked here so a preventable
// mistake never reaches the service as a raw 400.
const (
	maxNameLength        = 255
	maxDescriptionLength = 1000
	maxSQLLength         = 10000
	maxDimensions        = 20
	maxBusinessRules     = 100
)

// Input is the tool's typed input.
type Input struct {
	Name             string   `json:"name" jsonschema:"Required. Unique name for the new rule template, up to 255 characters, e.g. 'valid_email'. The name is the template's key: every other rule template tool addresses it by name."`
	SQL              string   `json:"sql" jsonschema:"Required. The parameterized SQL defining the check, up to 10000 characters. {{dq-jobname}} stands for the job's table and {{column}} for the column being checked, e.g. 'SELECT * FROM {{dq-jobname}} WHERE {{column}} > CURRENT_DATE'. The query returns the failing ('breaking') records."`
	Dialect          string   `json:"dialect" jsonschema:"Required. The SQL dialect the query is written in: 'snowflake', 'bigquery', 'oracle', 'sqlserver', 'spark', 'redshift', 'databricks', 'sap', 'athena' or 'trino' (postgres and mysql are not supported). The data quality service translates the SQL into the other dialects."`
	Dimensions       []string `json:"dimensions" jsonschema:"Required, 1-20 entries. Data quality dimensions (categories) the template's rules count towards, e.g. ['Validity'] or ['Completeness','Accuracy']."`
	Description      string   `json:"description" jsonschema:"Required, up to 1000 characters. What the template checks and when to use it, e.g. 'Fails rows whose date lies in the future.'"`
	TolerancePercent *float64 `json:"tolerancePercent,omitempty" jsonschema:"Optional. Percentage (0-100) of failing records a deployed rule allows before it is considered failed, e.g. 2 for 2%. Omit to let the data quality service apply its default."`
	Weight           *int     `json:"weight,omitempty" jsonschema:"Optional. Weight (0 or greater) each rule deployed from this template carries in its job's weighted data quality score. Omit to let the data quality service apply its default."`
	BusinessRules    []string `json:"businessRules,omitempty" jsonschema:"Optional, up to 100. Business Rule assets in the Collibra catalog this template implements, each given by exact name (e.g. 'Valid Email Rule') or by UUID. A name that matches no Business Rule asset is refused with the closest matches."`
	Confirm          bool     `json:"confirm,omitempty" jsonschema:"Safety checkpoint. false (default) returns a PREVIEW of the exact template that would be created and writes NOTHING. Set true to create it after the user has approved the preview."`
}

// TemplateDefinition is every field that will be, or was, written, so a preview
// cannot hide one.
type TemplateDefinition struct {
	Name                 string   `json:"name" jsonschema:"The template's name."`
	Description          string   `json:"description" jsonschema:"The template's description."`
	SQL                  string   `json:"sql" jsonschema:"The parameterized SQL the template runs."`
	Dialect              string   `json:"dialect" jsonschema:"The SQL dialect the query is written in."`
	Dimensions           []string `json:"dimensions" jsonschema:"Data quality dimensions the template's rules count towards."`
	TolerancePercent     *float64 `json:"tolerancePercent,omitempty" jsonschema:"Percentage of failing records allowed; absent when the service default applies."`
	Weight               *int     `json:"weight,omitempty" jsonschema:"Weight in the job's weighted score; absent when the service default applies."`
	BusinessRuleAssetIDs []string `json:"businessRuleAssetIds,omitempty" jsonschema:"UUIDs of the linked Business Rule assets, after resolving the names given in businessRules."`
}

// CreatedTemplate is the template as the service stored it.
type CreatedTemplate struct {
	ID             string             `json:"id" jsonschema:"Server-assigned identifier of the created template."`
	Template       TemplateDefinition `json:"template" jsonschema:"The template as stored."`
	ServerComputed map[string]any     `json:"serverComputed,omitempty" jsonschema:"Values the data quality service computed on create and returned as-is, such as the SQL translated into each supported dialect."`
}

// ExistingTemplate names the template that already holds the requested name.
type ExistingTemplate struct {
	ID          string `json:"id"`
	Name        string `json:"ruleTemplateName"`
	Description string `json:"description,omitempty"`
	IsSystem    bool   `json:"isSystem" jsonschema:"True when the existing template is built-in (system)."`
}

// Output is the typed response.
type Output struct {
	Status           OutputStatus        `json:"status" jsonschema:"'preview' when confirm was not set (nothing created); 'success' when the template was created; 'refused' when the name is taken, a business rule was not found, or the data quality service rejected the SQL (nothing created); 'validation_error' for bad inputs; 'error' for downstream failures."`
	Message          string              `json:"message" jsonschema:"Human-readable summary, or why the template was not created."`
	Preview          *TemplateDefinition `json:"preview,omitempty" jsonschema:"The exact template that would be created, when confirm=false."`
	Created          *CreatedTemplate    `json:"created,omitempty" jsonschema:"The created template with its id and server-computed values, on success."`
	ExistingTemplate *ExistingTemplate   `json:"existingTemplate,omitempty" jsonschema:"The template that already has this name, when refused for that reason."`
	Guidance         string              `json:"guidance,omitempty" jsonschema:"What to do next."`
}

// NewTool returns the registered tool.
func NewTool(collibraClient *http.Client) *chip.Tool[Input, Output] {
	return &chip.Tool[Input, Output]{
		Name:  "create_data_quality_rule_template",
		Title: "Create Data Quality Rule Template",
		Description: "Create a reusable data quality rule template — a parameterized SQL check, with {{dq-jobname}} standing for the job's table and {{column}} for the column being checked, that can later be deployed as concrete rules " +
			"(checks on a table's data; Collibra calls them 'monitors') on many data quality jobs (a job, also called a 'dataset', is a saved check on ONE database table). " +
			"Creating a template checks no data by itself: it adds an entry to the template library. " +
			"Typical flow: write the SQL first with generate_data_quality_rule_sql using output=template, create the template here, then deploy it to jobs and columns with deploy_data_quality_rule_template. " +
			"To change an existing template use edit_data_quality_rule_template; for a one-off check on one job use create_data_quality_rule. " +
			"name, sql, dialect, dimensions and description are required. tolerancePercent is the percentage of failing records a deployed rule allows; weight is each deployed rule's weight in its job's weighted score. " +
			"businessRules links the template to Business Rule assets in the catalog, by exact name or UUID. " +
			"Refuses, creating nothing, when the name is already taken (naming the existing template), when a business rule cannot be found (listing the closest matches), or when the data quality service rejects the SQL (returning its message). " +
			"Built around a confirm checkpoint: confirm=false (default) returns a PREVIEW and writes nothing; confirm=true creates the template and returns its id plus server-computed values such as the SQL translated into each dialect. " +
			"Requires permission to manage rule templates. " +
			"Example user requests: \"Create a template that checks a date column is never in the future.\"; \"Make a reusable email-format template linked to the Valid Email Rule.\"",
		Handler:     handler(collibraClient),
		Permissions: []string{},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: chip.Ptr(false), IdempotentHint: false, OpenWorldHint: chip.Ptr(false)},
	}
}

func handler(collibraClient *http.Client) chip.ToolHandlerFunc[Input, Output] {
	return func(ctx context.Context, input Input) (Output, error) {
		definition, out := validate(input)
		if out != nil {
			return *out, nil
		}
		if out := refuseTakenName(ctx, collibraClient, definition.Name); out != nil {
			return *out, nil
		}
		ids, out := resolveBusinessRules(ctx, collibraClient, input.BusinessRules)
		if out != nil {
			return *out, nil
		}
		definition.BusinessRuleAssetIDs = ids

		if !input.Confirm {
			return Output{
				Status:   StatusPreview,
				Message:  fmt.Sprintf("Ready to create rule template %q. Nothing has been created yet.", definition.Name),
				Preview:  definition,
				Guidance: "Review every field with the user, then call again with the same inputs and confirm=true. The data quality service validates the SQL on create.",
			}, nil
		}
		return create(ctx, collibraClient, definition), nil
	}
}

// validate checks every documented constraint before any network call and
// returns the trimmed definition the tool would write.
func validate(input Input) (*TemplateDefinition, *Output) {
	name := strings.TrimSpace(input.Name)
	sql := strings.TrimSpace(input.SQL)
	dialect := strings.TrimSpace(input.Dialect)
	description := strings.TrimSpace(input.Description)

	switch {
	case name == "":
		return nil, invalid("name is required — the unique name of the template to create, e.g. 'valid_email'.")
	case len(name) > maxNameLength:
		return nil, invalid(fmt.Sprintf("name is %d characters; the maximum is %d.", len(name), maxNameLength))
	case sql == "":
		return nil, invalid("sql is required — the parameterized SQL returning the failing records, using {{dq-jobname}} for the table and {{column}} for the column.")
	case len(sql) > maxSQLLength:
		return nil, invalid(fmt.Sprintf("sql is %d characters; the maximum is %d.", len(sql), maxSQLLength))
	case dialect == "":
		return nil, invalid("dialect is required — one of 'snowflake', 'bigquery', 'oracle', 'sqlserver', 'spark', 'redshift', 'databricks', 'sap', 'athena' or 'trino'.")
	case description == "":
		return nil, invalid("description is required — a short explanation of what the template checks.")
	case len(description) > maxDescriptionLength:
		return nil, invalid(fmt.Sprintf("description is %d characters; the maximum is %d.", len(description), maxDescriptionLength))
	case input.TolerancePercent != nil && (*input.TolerancePercent < 0 || *input.TolerancePercent > 100):
		return nil, invalid(fmt.Sprintf("tolerancePercent is %v; it must be a percentage between 0 and 100, e.g. 2 for 2%%.", *input.TolerancePercent))
	case input.Weight != nil && *input.Weight < 0:
		return nil, invalid(fmt.Sprintf("weight is %d; it must be 0 or greater.", *input.Weight))
	case len(input.BusinessRules) > maxBusinessRules:
		return nil, invalid(fmt.Sprintf("businessRules has %d entries; the maximum is %d.", len(input.BusinessRules), maxBusinessRules))
	}
	dimensions, out := cleanDimensions(input.Dimensions)
	if out != nil {
		return nil, out
	}
	return &TemplateDefinition{
		Name:             name,
		Description:      description,
		SQL:              sql,
		Dialect:          dialect,
		Dimensions:       dimensions,
		TolerancePercent: input.TolerancePercent,
		Weight:           input.Weight,
	}, nil
}

// cleanDimensions trims the supplied dimensions and enforces the API's
// at-least-one, at-most-twenty rule.
func cleanDimensions(dimensions []string) ([]string, *Output) {
	cleaned := make([]string, 0, len(dimensions))
	for _, dimension := range dimensions {
		if trimmed := strings.TrimSpace(dimension); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	switch {
	case len(cleaned) == 0:
		return nil, invalid("dimensions is required — at least one data quality dimension, e.g. ['Validity'].")
	case len(cleaned) > maxDimensions:
		return nil, invalid(fmt.Sprintf("dimensions has %d entries; the maximum is %d.", len(cleaned), maxDimensions))
	}
	return cleaned, nil
}

// refuseTakenName returns a refusal naming the existing template when the name
// is already in use, or nil when it is free.
func refuseTakenName(ctx context.Context, collibraClient *http.Client, name string) *Output {
	existing, err := clients.GetDQRuleTemplate(ctx, collibraClient, name)
	if errors.Is(err, clients.ErrDQRuleTemplateNotFound) {
		return nil
	}
	if err != nil {
		return downstreamError(err, "checking whether the name is free", false)
	}
	return &Output{
		Status:  StatusRefused,
		Message: fmt.Sprintf("A rule template named %q already exists (id %s), so nothing was created.", existing.Name, existing.ID),
		ExistingTemplate: &ExistingTemplate{
			ID:          existing.ID,
			Name:        existing.Name,
			Description: existing.Description,
			IsSystem:    existing.IsSystem,
		},
		Guidance: "Choose a different name, or change the existing template with edit_data_quality_rule_template.",
	}
}

func resolveBusinessRules(ctx context.Context, collibraClient *http.Client, refs []string) ([]string, *Output) {
	ids, problems, err := clients.ResolveBusinessRuleAssetRefs(ctx, collibraClient, refs)
	if err != nil {
		return nil, &Output{
			Status:   StatusError,
			Message:  fmt.Sprintf("Could not look up the businessRules: %s", dqtemplate.SafeErr(err)),
			Guidance: "Retry, or pass Business Rule asset UUIDs instead of names. Nothing was created.",
		}
	}
	if len(problems) > 0 {
		return nil, &Output{
			Status:   StatusRefused,
			Message:  "Not every business rule could be found: " + strings.Join(problems, "; ") + ". Nothing was created.",
			Guidance: "Pick one of the closest matches with the user, or remove the entry, and call again.",
		}
	}
	return ids, nil
}

func create(ctx context.Context, collibraClient *http.Client, definition *TemplateDefinition) Output {
	created, err := clients.CreateDQRuleTemplate(ctx, collibraClient, clients.DQRuleTemplateWriteRequest{
		Name:                 definition.Name,
		Description:          definition.Description,
		SQL:                  definition.SQL,
		Dialect:              definition.Dialect,
		Dimensions:           definition.Dimensions,
		TolerancePercent:     definition.TolerancePercent,
		Weight:               definition.Weight,
		BusinessRuleAssetIDs: definition.BusinessRuleAssetIDs,
	})
	switch {
	case errors.Is(err, clients.ErrDQRuleTemplateNameTaken):
		return Output{
			Status:   StatusRefused,
			Message:  fmt.Sprintf("A rule template named %q already exists, so nothing was created.", definition.Name),
			Guidance: "Choose a different name, or change the existing template with edit_data_quality_rule_template.",
		}
	case errors.Is(err, clients.ErrDQRuleTemplateRejected):
		return Output{
			Status:   StatusRefused,
			Message:  fmt.Sprintf("The data quality service rejected template %q, so nothing was created: %s", definition.Name, dqtemplate.SafeErr(err)),
			Guidance: "Most often the SQL fails validation or cannot be translated from the declared dialect. Correct it as the message says and call again; retrying unchanged fails the same way.",
		}
	case err != nil:
		return *downstreamError(err, "creating the template", true)
	}
	return Output{
		Status:  StatusSuccess,
		Message: fmt.Sprintf("Created rule template %q (id %s).", created.Name, created.ID),
		Created: &CreatedTemplate{
			ID: created.ID,
			Template: TemplateDefinition{
				Name:                 created.Name,
				Description:          created.Description,
				SQL:                  created.SQL,
				Dialect:              created.Dialect,
				Dimensions:           created.Dimensions,
				TolerancePercent:     created.TolerancePercent,
				Weight:               created.Weight,
				BusinessRuleAssetIDs: created.BusinessRuleAssetIDs,
			},
			ServerComputed: serverComputed(created.Raw),
		},
		Guidance: "Deploy the template to jobs and columns with deploy_data_quality_rule_template.",
	}
}

// modelledFields are the response keys already returned in CreatedTemplate.
var modelledFields = []string{"id", "ruleTemplateName", "description", "sql", "dialect", "dimensions", "tolerancePercent", "weight", "businessRuleAssetIds"}

// serverComputed is every response field CreatedTemplate does not already carry.
func serverComputed(raw map[string]any) map[string]any {
	extra := make(map[string]any, len(raw))
	for key, value := range raw {
		extra[key] = value
	}
	for _, key := range modelledFields {
		delete(extra, key)
	}
	if len(extra) == 0 {
		return nil
	}
	return extra
}

func invalid(message string) *Output {
	return &Output{
		Status:   StatusValidationError,
		Message:  message,
		Guidance: "Correct the input and call again. Nothing was created.",
	}
}

func downstreamError(err error, action string, writeInFlight bool) *Output {
	return &Output{
		Status:   StatusError,
		Message:  fmt.Sprintf("Failed while %s: %s", action, dqtemplate.SafeErr(err)),
		Guidance: dqtemplate.ServiceGuidance(err, writeInFlight),
	}
}
