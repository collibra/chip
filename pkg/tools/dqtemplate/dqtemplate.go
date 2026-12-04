// Package dqtemplate holds what the data quality rule template tools share:
// looking a template up by name with closest-match suggestions, the deployed-rule
// shape they all report, and rendering downstream errors for the model.
package dqtemplate

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/collibra/chip/pkg/clients"
)

// maxClosestMatches caps the template names suggested for an unknown name.
const maxClosestMatches = 5

// DeployedRule is one rule deployed from a template. The data quality API has no
// rule id: a rule is identified by its name plus the job it runs on.
type DeployedRule struct {
	JobName       string `json:"jobName" jsonschema:"The data quality job (a saved check on one database table, also called a 'dataset') the rule runs on."`
	RuleName      string `json:"ruleName" jsonschema:"The deployed rule's name. Together with jobName it identifies the rule."`
	ColumnName    string `json:"columnName,omitempty" jsonschema:"The column the rule checks, when the template is column-level."`
	LastRunStatus string `json:"lastRunStatus,omitempty" jsonschema:"Outcome of the rule's most recent run as reported by the data quality service, e.g. PASSED or BREAKING; absent when the rule has not run."`
}

// FindTemplate reads a template by name. When no template has that name it
// returns a nil template and the names of the closest existing templates, so the
// caller can refuse with suggestions instead of an opaque 404.
func FindTemplate(ctx context.Context, client *http.Client, name string) (*clients.DQRuleTemplate, []string, error) {
	template, err := clients.GetDQRuleTemplate(ctx, client, name)
	if err == nil {
		return template, nil, nil
	}
	if !errors.Is(err, clients.ErrDQRuleTemplateNotFound) {
		return nil, nil, err
	}
	closest, err := ClosestTemplateNames(ctx, client, name)
	if err != nil {
		return nil, nil, err
	}
	return nil, closest, nil
}

// ClosestTemplateNames suggests existing templates for a name that matched none:
// those whose name contains the whole name, else those containing its longest
// words.
func ClosestTemplateNames(ctx context.Context, client *http.Client, name string) ([]string, error) {
	var names []string
	for _, fragment := range searchFragments(name) {
		list, err := clients.ListDQRuleTemplates(ctx, client, clients.ListDQRuleTemplatesParams{Name: fragment, Limit: maxClosestMatches})
		if err != nil {
			return nil, err
		}
		for _, template := range list.Results {
			if !slices.Contains(names, template.Name) {
				names = append(names, template.Name)
			}
		}
		if len(names) >= maxClosestMatches {
			return names[:maxClosestMatches], nil
		}
	}
	return names, nil
}

var wordSeparators = regexp.MustCompile(`[^A-Za-z0-9]+`)

// searchFragments is the whole name followed by its words of three or more
// characters, longest first.
func searchFragments(name string) []string {
	fragments := []string{name}
	var words []string
	for _, word := range wordSeparators.Split(name, -1) {
		if len(word) >= 3 && word != name && !slices.Contains(words, word) {
			words = append(words, word)
		}
	}
	slices.SortStableFunc(words, func(a, b string) int { return len(b) - len(a) })
	return append(fragments, words...)
}

// NotFoundMessage tells the model the template does not exist and offers the
// closest names.
func NotFoundMessage(name string, closest []string) string {
	if len(closest) == 0 {
		return fmt.Sprintf("No rule template is named %q, and no template has a similar name. Use list_data_quality_rule_templates to see what exists.", name)
	}
	return fmt.Sprintf("No rule template is named %q. Closest matches: %s.", name, QuoteAll(closest))
}

// ToDeployedRules converts the API's deployments into the tools' shape.
func ToDeployedRules(deployments []clients.DQTemplateDeployment) []DeployedRule {
	rules := make([]DeployedRule, 0, len(deployments))
	for _, d := range deployments {
		rule := DeployedRule{JobName: d.JobName, RuleName: d.DeployedRuleName, ColumnName: d.ColumnName}
		if d.LastRunStatus != nil {
			rule.LastRunStatus = *d.LastRunStatus
		}
		rules = append(rules, rule)
	}
	return rules
}

// QuoteAll renders names as a comma-separated list of quoted strings.
func QuoteAll(names []string) string {
	quoted := make([]string, 0, len(names))
	for _, name := range names {
		quoted = append(quoted, fmt.Sprintf("%q", name))
	}
	return strings.Join(quoted, ", ")
}

// ServiceGuidance is what to do next after a downstream failure, keyed on the
// failures that say nothing about the inputs. writeInFlight marks a failure
// during a write, whose outcome a 5xx leaves unknown.
func ServiceGuidance(err error, writeInFlight bool) string {
	switch {
	case errors.Is(err, clients.ErrDQUnauthenticated):
		return "Your Collibra session or token is missing or expired. Re-authenticate and retry."
	case errors.Is(err, clients.ErrDQForbidden):
		return "You lack the data quality permission this needs (managing or deploying rule templates). Ask a Collibra administrator."
	case errors.Is(err, clients.ErrDQServiceError) && writeInFlight:
		return "The data quality service failed mid-write, so it is not known whether the change took effect. Read the template back with get_data_quality_rule_template before retrying."
	case errors.Is(err, clients.ErrDQServiceError):
		return "The data quality service failed. Retry shortly, and contact your Collibra administrator if it persists."
	}
	return "Check the message above, correct the input if it names one, and retry."
}

// maxErrMessage caps how much of a downstream error is forwarded to the model.
// These endpoints only validate author-supplied SQL and names without running
// it, so the body is the author's own content and must survive long enough for
// the agent to self-correct.
const maxErrMessage = 600

// SafeErr renders a downstream error for the model with a length cap, keeping the
// leading text where the error class and the actionable detail live.
func SafeErr(err error) string {
	if err == nil {
		return "no additional detail"
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > maxErrMessage {
		return msg[:maxErrMessage] + "… (truncated)"
	}
	return msg
}
