package get_dq_rule_template_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/collibra/chip/pkg/tools/get_dq_rule_template"
	"github.com/collibra/chip/pkg/tools/testutil"
)

const validEmailJSON = `{
  "id": "6f1c2a9e-0000-4000-8000-000000000001",
  "ruleTemplateName": "valid_email",
  "description": "Fails rows whose value is not a well-formed email address.",
  "sql": "SELECT * FROM {{dq-jobname}} WHERE NOT REGEXP_LIKE({{column}}, '^[^@]+@[^@]+$')",
  "dialect": "snowflake",
  "dimensions": ["Validity"],
  "isSystem": false,
  "deployedRuleCount": 30
}`

// deploymentsJSON renders n deployments the way DQ returns them.
func deploymentsJSON(n int) string {
	rows := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		rows = append(rows, fmt.Sprintf(`{"jobName":"job_%02d","deployedRuleName":"valid_email_email_%02d","columnName":"email","lastRun":"2026-11-30T10:00:00Z","lastRunStatus":"PASSED","creator":{"userId":"u1","userName":"steward"}}`, i, i))
	}
	return fmt.Sprintf(`{"results":[%s],"total":%d,"offset":0,"limit":%d}`, strings.Join(rows, ","), n, n)
}

func deploymentsServer(t *testing.T, deployments string) *testutil.RecordingServer {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, validEmailJSON)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}/deployments", http.StatusOK, deployments)
	return s
}

func TestGetWithDeployments_PagesTo25AndOffersMore(t *testing.T) {
	s := deploymentsServer(t, deploymentsJSON(30))

	out, err := get_dq_rule_template.NewTool(s.Client).Handler(t.Context(), get_dq_rule_template.Input{RuleTemplateName: "valid_email", IncludeDeployments: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Status != get_dq_rule_template.StatusSuccess || out.Deployments == nil {
		t.Fatalf("status = %q, deployments = %+v (%s)", out.Status, out.Deployments, out.Message)
	}
	if got := len(out.Deployments.Rules); got != 25 {
		t.Errorf("returned %d rules, want 25", got)
	}
	if out.Deployments.Total != 30 || out.Deployments.Returned != 25 {
		t.Errorf("total/returned = %d/%d, want 30/25", out.Deployments.Total, out.Deployments.Returned)
	}
	if !strings.Contains(out.Deployments.More, "limit") || !strings.Contains(out.Deployments.More, "deploymentFilter") {
		t.Errorf("more = %q, want an offer to raise limit or narrow with deploymentFilter", out.Deployments.More)
	}
	first := out.Deployments.Rules[0]
	if first.JobName != "job_01" || first.RuleName != "valid_email_email_01" || first.ColumnName != "email" || first.LastRunStatus != "PASSED" {
		t.Errorf("first rule = %+v", first)
	}
	if out.Template == nil || out.Template.Name != "valid_email" {
		t.Errorf("template = %+v", out.Template)
	}
}

func TestGetWithDeployments_NoDeploymentsIsEmptyListNotError(t *testing.T) {
	s := deploymentsServer(t, `{"results":[],"total":0,"offset":0,"limit":0}`)

	out, _ := get_dq_rule_template.NewTool(s.Client).Handler(t.Context(), get_dq_rule_template.Input{RuleTemplateName: "valid_email", IncludeDeployments: true})
	if out.Status != get_dq_rule_template.StatusSuccess {
		t.Fatalf("status = %q, want success (%s)", out.Status, out.Message)
	}
	if out.Deployments == nil || out.Deployments.Rules == nil || len(out.Deployments.Rules) != 0 || out.Deployments.Total != 0 {
		t.Fatalf("deployments = %+v, want an empty, non-nil list", out.Deployments)
	}
	if out.Deployments.More != "" {
		t.Errorf("more = %q, want none", out.Deployments.More)
	}
}

func TestGetWithDeployments_FilterMatchesRuleOrJobName(t *testing.T) {
	s := deploymentsServer(t, `{"results":[
	  {"jobName":"marketing_subscribers","deployedRuleName":"valid_email_email","columnName":"email","lastRunStatus":"BREAKING"},
	  {"jobName":"crm_contacts","deployedRuleName":"valid_email_work_email","columnName":"work_email"},
	  {"jobName":"billing","deployedRuleName":"marketing_valid_email","columnName":"contact"}
	],"total":3}`)

	out, _ := get_dq_rule_template.NewTool(s.Client).Handler(t.Context(), get_dq_rule_template.Input{RuleTemplateName: "valid_email", IncludeDeployments: true, DeploymentFilter: "MARKETING"})
	if out.Deployments == nil || out.Deployments.Total != 2 {
		t.Fatalf("deployments = %+v, want the 2 rules matching 'marketing' by job or rule name", out.Deployments)
	}
	if out.Deployments.Rules[0].LastRunStatus != "BREAKING" || out.Deployments.Rules[1].LastRunStatus != "" {
		t.Errorf("rules = %+v", out.Deployments.Rules)
	}
}

func TestGetWithoutIncludeDeployments_DoesNotReadThem(t *testing.T) {
	s := deploymentsServer(t, deploymentsJSON(3))

	out, _ := get_dq_rule_template.NewTool(s.Client).Handler(t.Context(), get_dq_rule_template.Input{RuleTemplateName: "valid_email"})
	if out.Deployments != nil {
		t.Errorf("deployments = %+v, want none by default", out.Deployments)
	}
	if got := len(s.Requests(http.MethodGet, "/rest/dq/1.0/ruleTemplates/valid_email/deployments")); got != 0 {
		t.Errorf("deployments endpoint called %d times, want 0", got)
	}
}

func TestGetWithDeployments_LimitOutOfRange(t *testing.T) {
	s := deploymentsServer(t, deploymentsJSON(1))
	out, _ := get_dq_rule_template.NewTool(s.Client).Handler(t.Context(), get_dq_rule_template.Input{RuleTemplateName: "valid_email", IncludeDeployments: true, Limit: 5000})
	if out.Status != get_dq_rule_template.StatusValidationError {
		t.Fatalf("status = %q, want validation_error", out.Status)
	}
}

func TestGet_UnknownTemplateOffersClosestMatches(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusNotFound, `{"message":"Rule template not found"}`)
	s.Respond("GET /rest/dq/1.0/ruleTemplates", http.StatusOK, `{"results":[{"id":"t1","ruleTemplateName":"valid_email","isSystem":false,"deployedRuleCount":2}],"total":1,"offset":0,"limit":5}`)

	out, _ := get_dq_rule_template.NewTool(s.Client).Handler(t.Context(), get_dq_rule_template.Input{RuleTemplateName: "valid_emails"})
	if out.Status != get_dq_rule_template.StatusError || !strings.Contains(out.Message, `"valid_email"`) {
		t.Fatalf("status = %q, message = %q; want error naming valid_email as closest match", out.Status, out.Message)
	}
}
