// Package list_dq_rule_templates implements the list_dq_rule_templates MCP tool:
// it lists the data quality rule templates (built-in and custom) available in the
// connected DQ environment, so they can be chosen for deployment.
package list_dq_rule_templates

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/collibra/chip/pkg/chip"
	"github.com/collibra/chip/pkg/clients"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// OutputStatus is the overall outcome of a list_dq_rule_templates call.
type OutputStatus string

const (
	// StatusSuccess means the templates were returned.
	StatusSuccess OutputStatus = "success"
	// StatusValidationError means the inputs failed validation before any read.
	StatusValidationError OutputStatus = "validation_error"
	// StatusError means the templates could not be read due to a downstream error.
	StatusError OutputStatus = "error"
)

const defaultLimit = 100

// querySearchPageSize and querySearchMaxPages bound the scan a query makes: the
// DQ list endpoint cannot search descriptions, so a query reads the templates
// matching the other filters and searches them here.
const (
	querySearchPageSize = 1000
	querySearchMaxPages = 10
)

// Input is the tool's typed input. All fields are optional filters/pagination.
type Input struct {
	Name      string `json:"name,omitempty" jsonschema:"Optional. Partial-match filter on the template name."`
	Dimension string `json:"dimension,omitempty" jsonschema:"Optional. Filter by data quality dimension — a category such as Accuracy, Completeness or Validity (e.g. 'Completeness', 'Validity')."`
	IsSystem  *bool  `json:"isSystem,omitempty" jsonschema:"Optional. Filter by origin: true = built-in (system) templates only, false = custom user-defined templates only, omit = all."`
	Offset    int    `json:"offset,omitempty" jsonschema:"Optional. Pagination offset (min 0). Defaults to 0."`
	Limit     int    `json:"limit,omitempty" jsonschema:"Optional. Max templates to return (1-1000). Defaults to 100."`
	Query     string `json:"query,omitempty" jsonschema:"Optional. Search by purpose: words matched case-insensitively against each template's name, description and dimensions, e.g. 'completeness', 'email format' or 'future date'. Every meaningful word must match; filler words such as 'template' or 'check' are ignored. Combines with the other filters."`
}

// Template is one returned rule template.
type Template struct {
	Name        string   `json:"ruleTemplateName" jsonschema:"Template name — the key passed to get_data_quality_rule_template and deploy_data_quality_rule_template."`
	Description string   `json:"description,omitempty" jsonschema:"What the template checks."`
	SQL         string   `json:"sql,omitempty" jsonschema:"Parameterized SQL pattern (uses a {{column}} placeholder)."`
	Dimensions  []string `json:"dimensions,omitempty" jsonschema:"Data quality dimensions (categories such as Accuracy, Completeness, Validity) the template covers."`
	Tolerance   *int     `json:"tolerance,omitempty" jsonschema:"Legacy default tolerance — number of failing ('breaking') records allowed before a rule fails; a count, not a percentage — when set. See tolerancePercent for the percentage the template tools set."`
	// TolerancePercent is the percentage tolerance create/edit set.
	TolerancePercent *float64 `json:"tolerancePercent,omitempty" jsonschema:"Default tolerance as a percentage of failing records allowed before a deployed rule fails, when set. This is the value create_data_quality_rule_template and edit_data_quality_rule_template set."`
	IsSystem         bool     `json:"isSystem" jsonschema:"True for built-in (system) templates, false for custom user-defined ones."`
	// DeployedRuleCount is how many rules are deployed from the template.
	DeployedRuleCount int64 `json:"deployedRuleCount" jsonschema:"How many rules (checks on data quality jobs) are currently deployed from this template. Use get_data_quality_rule_template with includeDeployments=true to see them."`
}

// Output is the typed response.
type Output struct {
	Status    OutputStatus `json:"status" jsonschema:"'success' when templates were returned; 'validation_error' for bad inputs; 'error' for downstream DQ failures."`
	Message   string       `json:"message" jsonschema:"Human-readable summary."`
	Templates []Template   `json:"templates,omitempty" jsonschema:"The matching templates."`
	Total     int64        `json:"total" jsonschema:"Total number of matching templates (for pagination)."`
}

// NewTool returns the registered tool.
func NewTool(collibraClient *http.Client) *chip.Tool[Input, Output] {
	return &chip.Tool[Input, Output]{
		Name:  "list_data_quality_rule_templates",
		Title: "List Data Quality Rule Templates",
		Description: "List the data quality rule templates available in the connected DQ environment — built-in " +
			"(OOTB, i.e. out-of-the-box) templates plus any custom user-defined ones. Each template is a parameterized SQL pattern that " +
			"can be deployed as concrete rules (checks; Collibra calls them 'monitors') across columns via deploy_data_quality_rule_template. Optional filters: name, " +
			"dimension (a data-quality category such as Accuracy or Completeness), isSystem (built-in vs custom), and query, a search by purpose over each template's name, description and dimensions. " +
			"Each template carries deployedRuleCount, the number of rules currently deployed from it. Paginated (offset/limit). Read-only. " +
			"Example user questions: \"What completeness templates do we have?\"; \"Is there a template that checks email format?\"; \"Which custom templates are used the most?\"",
		Handler:     handler(collibraClient),
		Permissions: []string{},
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: chip.Ptr(false), IdempotentHint: true, OpenWorldHint: chip.Ptr(false)},
	}
}

func handler(collibraClient *http.Client) chip.ToolHandlerFunc[Input, Output] {
	return func(ctx context.Context, input Input) (Output, error) {
		if input.Offset < 0 {
			return Output{Status: StatusValidationError, Message: "offset must be >= 0."}, nil
		}
		limit := input.Limit
		if limit == 0 {
			limit = defaultLimit
		}
		if limit < 1 || limit > 1000 {
			return Output{Status: StatusValidationError, Message: "limit must be between 1 and 1000."}, nil
		}

		params := clients.ListDQRuleTemplatesParams{
			Name:      strings.TrimSpace(input.Name),
			Dimension: strings.TrimSpace(input.Dimension),
			IsSystem:  input.IsSystem,
			Offset:    input.Offset,
			Limit:     limit,
		}
		var list *clients.DQRuleTemplateList
		var err error
		truncated := false
		if words := queryWords(input.Query); len(words) > 0 {
			list, truncated, err = searchByQuery(ctx, collibraClient, params, words)
		} else {
			list, err = clients.ListDQRuleTemplates(ctx, collibraClient, params)
		}
		if err != nil {
			return Output{Status: StatusError, Message: fmt.Sprintf("Could not list templates: %v", err)}, nil
		}

		templates := make([]Template, 0, len(list.Results))
		for _, t := range list.Results {
			templates = append(templates, Template{
				Name:        t.Name,
				Description: t.Description,
				SQL:         t.SQL,
				Dimensions:  t.Dimensions,
				Tolerance:   t.Tolerance,
				IsSystem:    t.IsSystem,

				TolerancePercent: t.TolerancePercent,

				DeployedRuleCount: t.DeployedRuleCount,
			})
		}

		message := fmt.Sprintf("Returned %d of %d template(s).", len(templates), list.Total)
		if truncated {
			message += fmt.Sprintf(" The query searched only the first %d templates, so more may match; narrow with name, dimension or isSystem.", querySearchPageSize*querySearchMaxPages)
		}
		return Output{
			Status:    StatusSuccess,
			Message:   message,
			Templates: templates,
			Total:     list.Total,
		}, nil
	}
}

// fillerWords are dropped from a query: they describe every template, so
// requiring them would match nothing.
var fillerWords = map[string]bool{
	"a": true, "an": true, "the": true, "and": true, "or": true, "of": true, "for": true, "to": true, "in": true, "on": true,
	"is": true, "are": true, "do": true, "does": true, "we": true, "have": true, "what": true, "which": true, "that": true, "with": true,
	"template": true, "templates": true, "rule": true, "rules": true, "check": true, "checks": true, "dq": true, "quality": true, "data": true,
}

// queryWords splits a query into the lower-cased words a template must match.
func queryWords(query string) []string {
	var words []string
	for _, word := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(word) >= 2 && !fillerWords[word] {
			words = append(words, word)
		}
	}
	return words
}

// searchByQuery reads every template matching the server-side filters, keeps
// those matching all query words, and pages the result.
//
// truncated reports that the scan stopped at querySearchMaxPages pages with
// templates left unread, so total undercounts the matches.
func searchByQuery(ctx context.Context, collibraClient *http.Client, params clients.ListDQRuleTemplatesParams, words []string) (*clients.DQRuleTemplateList, bool, error) {
	var matched []clients.DQRuleTemplate
	truncated := true
	scan := params
	scan.Limit = querySearchPageSize
	for page := 0; page < querySearchMaxPages; page++ {
		scan.Offset = page * querySearchPageSize
		list, err := clients.ListDQRuleTemplates(ctx, collibraClient, scan)
		if err != nil {
			return nil, false, err
		}
		for _, t := range list.Results {
			if matchesAll(t, words) {
				matched = append(matched, t)
			}
		}
		if len(list.Results) < querySearchPageSize || int64(scan.Offset+len(list.Results)) >= list.Total {
			truncated = false
			break
		}
	}
	start := min(params.Offset, len(matched))
	end := min(start+params.Limit, len(matched))
	return &clients.DQRuleTemplateList{Results: matched[start:end], Total: int64(len(matched)), Offset: int64(params.Offset), Limit: int64(params.Limit)}, truncated, nil
}

// matchesAll reports whether every word, or its singular, appears in the
// template's name, description or dimensions.
func matchesAll(t clients.DQRuleTemplate, words []string) bool {
	text := strings.ToLower(t.Name + " " + strings.ReplaceAll(t.Name, "_", " ") + " " + t.Description + " " + strings.Join(t.Dimensions, " "))
	for _, word := range words {
		if !strings.Contains(text, word) && (len(word) <= 3 || !strings.Contains(text, strings.TrimSuffix(word, "s"))) {
			return false
		}
	}
	return true
}
