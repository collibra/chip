package clients

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Sentinel conditions callers need to tell apart from a generic failure when
// managing rule templates.
var (
	// ErrDQRuleTemplateNotFound means no template exists under the given name.
	ErrDQRuleTemplateNotFound = errors.New("rule template not found")
	// ErrDQRuleTemplateNameTaken means a template with that name already exists
	// (the create endpoint answers 409).
	ErrDQRuleTemplateNameTaken = errors.New("rule template name already taken")
	// ErrDQRuleTemplateRejected means the data quality service rejected the
	// template definition (400/422): invalid input, SQL that fails validation or
	// cannot be translated, or a link that is not a Business Rule asset. The
	// service's own message follows the sentinel in the error text.
	ErrDQRuleTemplateRejected = errors.New("rule template rejected by the data quality service")
	// ErrDQRuleNotFromTemplate means the rule is not currently linked to the
	// given template. The detach endpoint answers 400 for this and does not say
	// whether the rule is already standalone or belongs to another template.
	ErrDQRuleNotFromTemplate = errors.New("rule is not linked to this template")
	// ErrDQForbidden means the caller lacks the permission the endpoint needs.
	ErrDQForbidden = errors.New("missing permission in the data quality service")
	// ErrDQUnauthenticated means the data quality API rejected the caller's
	// credentials (401).
	ErrDQUnauthenticated = errors.New("not authenticated to the data quality service")
	// ErrDQServiceError means the data quality API failed on its side (5xx), so
	// whether a write took effect is unknown.
	ErrDQServiceError = errors.New("data quality service error")
)

// DQRuleTemplateWriteRequest is the create/update payload for a rule template
// (RuleTemplateWriteRequest).
//
// The update endpoint is a PUT (full replacement), not a PATCH: callers wanting
// partial-update semantics must read the template first and merge, otherwise
// omitted fields are wiped. On update, Name carries the template's new name; the
// path carries its current one.
type DQRuleTemplateWriteRequest struct {
	Name                 string   `json:"ruleTemplateName"`
	Description          string   `json:"description"`
	SQL                  string   `json:"sql"`
	Dialect              string   `json:"dialect"`
	Dimensions           []string `json:"dimensions"`
	TolerancePercent     *float64 `json:"tolerancePercent,omitempty"`
	Weight               *int     `json:"weight,omitempty"`
	BusinessRuleAssetIDs []string `json:"businessRuleAssetIds,omitempty"`
}

// DQCreatedRuleTemplate is the create response: the stored template plus every
// field of the raw response, so values the service computes (dialect
// translations, defaults) reach the caller even when this client does not model
// them.
type DQCreatedRuleTemplate struct {
	DQRuleTemplate
	Raw map[string]any
}

// CreateDQRuleTemplate creates a rule template —
// POST /rest/dq/1.0/ruleTemplates. Returns the created template with its
// server-assigned id.
func CreateDQRuleTemplate(ctx context.Context, client *http.Client, request DQRuleTemplateWriteRequest) (*DQCreatedRuleTemplate, error) {
	const op = "creating dq rule template"
	respBody, status, err := dqDo(ctx, client, http.MethodPost, "/rest/dq/1.0/ruleTemplates", request)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	if status != http.StatusCreated && status != http.StatusOK {
		if status == http.StatusConflict {
			return nil, fmt.Errorf("%s: %w: %q: %s", op, ErrDQRuleTemplateNameTaken, request.Name, string(respBody))
		}
		return nil, dqTemplateWriteError(op, status, respBody)
	}
	var created DQCreatedRuleTemplate
	if err := json.Unmarshal(respBody, &created.DQRuleTemplate); err != nil {
		return nil, fmt.Errorf("%s: decoding response: %w", op, err)
	}
	if err := json.Unmarshal(respBody, &created.Raw); err != nil {
		return nil, fmt.Errorf("%s: decoding response: %w", op, err)
	}
	return &created, nil
}

// DQRuleTemplateUpdateResult is the update response (RuleTemplateUpdateResult):
// the updated template plus one outcome per rule the change cascaded onto, so a
// partial cascade (some deployments SKIPPED or FAILED) is visible to the caller.
type DQRuleTemplateUpdateResult struct {
	RuleTemplate DQRuleTemplate            `json:"ruleTemplate"`
	Deployments  []DQTemplateDeployOutcome `json:"deployments"`
}

// UpdateDQRuleTemplate replaces a rule template —
// PUT /rest/dq/1.0/ruleTemplates/{ruleTemplateName}.
//
// The change ALWAYS cascades to every rule deployed from the template, in a
// single transaction; the API exposes no way to update the definition alone. The
// returned per-deployment outcomes report which rules took the change.
func UpdateDQRuleTemplate(ctx context.Context, client *http.Client, ruleTemplateName string, request DQRuleTemplateWriteRequest) (*DQRuleTemplateUpdateResult, error) {
	const op = "updating dq rule template"
	respBody, status, err := dqDo(ctx, client, http.MethodPut, dqRuleTemplatePath(ruleTemplateName), request)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	if status != http.StatusOK {
		if status == http.StatusNotFound {
			return nil, fmt.Errorf("%s: %w: %q: %s", op, ErrDQRuleTemplateNotFound, ruleTemplateName, string(respBody))
		}
		return nil, dqTemplateWriteError(op, status, respBody)
	}
	var result DQRuleTemplateUpdateResult
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("%s: decoding response: %w", op, err)
	}
	return &result, nil
}

// DeleteDQRuleTemplate deletes a rule template —
// DELETE /rest/dq/1.0/ruleTemplates/{ruleTemplateName}?deleteDeployments=. When
// deleteDeployments is true every rule deployed from the template is deleted
// with it, run history included.
//
// The endpoint is idempotent: it answers 204 even when no template matched, so
// callers that need to report "no such template" must check for it beforehand.
func DeleteDQRuleTemplate(ctx context.Context, client *http.Client, ruleTemplateName string, deleteDeployments bool) error {
	const op = "deleting dq rule template"
	path := dqRuleTemplatePath(ruleTemplateName) + "?deleteDeployments=" + strconv.FormatBool(deleteDeployments)
	respBody, status, err := dqDo(ctx, client, http.MethodDelete, path, nil)
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	if status == http.StatusNoContent || status == http.StatusOK {
		return nil
	}
	return dqTemplateWriteError(op, status, respBody)
}

// dqRuleDetachRequest is the detach payload (RuleTemplateDetachRequest). A
// deployment has no id of its own, so the rule is addressed by the job it runs
// on plus its deployed name.
type dqRuleDetachRequest struct {
	JobName          string `json:"jobName"`
	DeployedRuleName string `json:"deployedRuleName"`
}

// DetachDQRuleFromTemplate unlinks one deployed rule from its template —
// POST /rest/dq/1.0/ruleTemplates/{ruleTemplateName}/detach. The rule and its
// run history are kept as a standalone rule; later template changes no longer
// reach it. The link cannot be restored.
func DetachDQRuleFromTemplate(ctx context.Context, client *http.Client, ruleTemplateName, jobName, deployedRuleName string) error {
	const op = "detaching dq rule from template"
	path := dqRuleTemplatePath(ruleTemplateName) + "/detach"
	respBody, status, err := dqDo(ctx, client, http.MethodPost, path, dqRuleDetachRequest{
		JobName:          jobName,
		DeployedRuleName: deployedRuleName,
	})
	if err != nil {
		return fmt.Errorf("%s: %w", op, err)
	}
	switch status {
	case http.StatusNoContent, http.StatusOK:
		return nil
	case http.StatusBadRequest:
		return fmt.Errorf("%s: %w: %q on job %q: %s", op, ErrDQRuleNotFromTemplate, deployedRuleName, jobName, string(respBody))
	default:
		return dqTemplateWriteError(op, status, respBody)
	}
}

// DQTemplateDeployment is one rule currently deployed from a template
// (RuleTemplateDeployment). A deployment has no id of its own: jobName +
// deployedRuleName is its identity, which is also how the detach endpoint
// addresses it.
type DQTemplateDeployment struct {
	JobName          string  `json:"jobName"`
	DeployedRuleName string  `json:"deployedRuleName"`
	ColumnName       string  `json:"columnName,omitempty"`
	LastRun          *string `json:"lastRun,omitempty"`
	LastRunStatus    *string `json:"lastRunStatus,omitempty"`
}

// dqTemplateDeploymentList is the deployments envelope
// (RuleTemplateDeploymentPaginated).
type dqTemplateDeploymentList struct {
	Results []DQTemplateDeployment `json:"results"`
	Total   int64                  `json:"total"`
}

// ListDQRuleTemplateDeployments reads every rule currently deployed from a
// template — GET /rest/dq/1.0/ruleTemplates/{ruleTemplateName}/deployments.
//
// The endpoint takes no paging parameters and always returns the full set, so
// callers that need a bounded page slice the result themselves.
func ListDQRuleTemplateDeployments(ctx context.Context, client *http.Client, ruleTemplateName string) ([]DQTemplateDeployment, error) {
	const op = "listing dq rule template deployments"
	respBody, status, err := dqDo(ctx, client, http.MethodGet, dqRuleTemplatePath(ruleTemplateName)+"/deployments", nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	if status != http.StatusOK {
		switch status {
		case http.StatusNotFound:
			return nil, fmt.Errorf("%s: %w: %q: %s", op, ErrDQRuleTemplateNotFound, ruleTemplateName, string(respBody))
		case http.StatusForbidden:
			return nil, fmt.Errorf("%s: %w (viewing deployments needs the deploy-templates permission): %s", op, ErrDQForbidden, string(respBody))
		default:
			return nil, dqStatusError(op, status, respBody)
		}
	}
	var list dqTemplateDeploymentList
	if err := json.Unmarshal(respBody, &list); err != nil {
		return nil, fmt.Errorf("%s: decoding response: %w", op, err)
	}
	if list.Results == nil {
		list.Results = []DQTemplateDeployment{}
	}
	return list.Results, nil
}

func dqRuleTemplatePath(ruleTemplateName string) string {
	return "/rest/dq/1.0/ruleTemplates/" + url.PathEscape(ruleTemplateName)
}

// dqTemplateWriteError maps the statuses every template write endpoint shares.
func dqTemplateWriteError(op string, status int, respBody []byte) error {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return fmt.Errorf("%s: %w (status %d): %s", op, ErrDQRuleTemplateRejected, status, string(respBody))
	case http.StatusForbidden:
		return fmt.Errorf("%s: %w (managing rule templates): %s", op, ErrDQForbidden, string(respBody))
	default:
		return dqStatusError(op, status, respBody)
	}
}

// dqStatusError describes a status the caller has no specific branch for. 401
// and 5xx wrap a sentinel so tools can give targeted guidance; the "status N"
// text is kept in every case.
func dqStatusError(op string, status int, respBody []byte) error {
	switch {
	case status == http.StatusUnauthorized:
		return fmt.Errorf("%s: %w (status %d): %s", op, ErrDQUnauthenticated, status, string(respBody))
	case status >= http.StatusInternalServerError:
		return fmt.Errorf("%s: %w (status %d): %s", op, ErrDQServiceError, status, string(respBody))
	default:
		return fmt.Errorf("%s: unexpected status %d: %s", op, status, string(respBody))
	}
}
