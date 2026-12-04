package remove_dq_rule_template_link_test

import (
	"net/http"
	"strings"
	"testing"

	tool "github.com/collibra/chip/pkg/tools/remove_dq_rule_template_link"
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
  "deployedRuleCount": 3
}`

const deploymentsJSON = `{"results":[
  {"jobName":"marketing_subscribers","deployedRuleName":"valid_email_email","columnName":"email","lastRunStatus":"PASSED"},
  {"jobName":"crm_contacts","deployedRuleName":"valid_email_email","columnName":"email"},
  {"jobName":"crm_contacts","deployedRuleName":"valid_email_work_email","columnName":"work_email"}
],"total":3,"offset":0,"limit":3}`

const marketingJobJSON = `{
  "jobName": "marketing_subscribers",
  "jobType": "PUSHDOWN",
  "dataLocation": {"connectionId": "c1", "schemaName": "PUBLIC", "tableName": "SUBSCRIBERS"},
  "monitoringSettings": {
    "customMonitors": [
      {"monitorName": "row_count_check", "customQuery": "SELECT COUNT(*) FROM @marketing_subscribers", "isActive": true},
      {"monitorName": "valid_email_email", "customQuery": "SELECT * FROM @marketing_subscribers WHERE NOT REGEXP_LIKE(email, '^[^@]+@[^@]+$')", "primaryColumn": "email", "description": "Fails rows whose value is not a well-formed email address.", "dimensions": ["Validity"], "tolerance": 0, "isActive": true, "isSuppressed": false}
    ]
  }
}`

const jobPath = "/rest/dq/1.0/jobs/marketing_subscribers"
const detachPath = "/rest/dq/1.0/ruleTemplates/valid_email/detach"

func linkServer(t *testing.T) *testutil.RecordingServer {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, validEmailJSON)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}/deployments", http.StatusOK, deploymentsJSON)
	s.Respond("POST /rest/dq/1.0/ruleTemplates/{name}/detach", http.StatusNoContent, "")
	s.Respond("GET /rest/dq/1.0/jobs/marketing_subscribers", http.StatusOK, marketingJobJSON)
	return s
}

func marketingRule() []tool.RuleRef {
	return []tool.RuleRef{{RuleName: "valid_email_email", JobName: "marketing_subscribers"}}
}

func TestRemoveLink_ConfirmDetachesAndReadsBackStandaloneDefinition(t *testing.T) {
	s := linkServer(t)

	out, err := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{TemplateName: "valid_email", Rules: marketingRule(), Confirm: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Status != tool.StatusSuccess || len(out.Rules) != 1 {
		t.Fatalf("status = %q rules = %+v (%s)", out.Status, out.Rules, out.Message)
	}
	detaches := s.Requests(http.MethodPost, detachPath)
	if len(detaches) != 1 {
		t.Fatalf("detach calls = %d, want 1", len(detaches))
	}
	body := testutil.JSONBody(t, detaches[0])
	if body["jobName"] != "marketing_subscribers" || body["deployedRuleName"] != "valid_email_email" {
		t.Errorf("detach body = %v", body)
	}
	if len(s.Requests(http.MethodGet, jobPath)) != 1 {
		t.Errorf("job read-back calls = %d, want 1", len(s.Requests(http.MethodGet, jobPath)))
	}
	rule := out.Rules[0]
	if rule.Outcome != tool.OutcomeDetached || rule.Definition == nil {
		t.Fatalf("rule = %+v, want detached with a definition", rule)
	}
	if !strings.Contains(rule.Definition.SQL, "REGEXP_LIKE(email") || rule.Definition.ColumnName != "email" || !rule.Definition.IsActive {
		t.Errorf("definition = %+v, want the rule read back from the job", rule.Definition)
	}
}

func TestRemoveLink_PreviewShowsCurrentDefinitionAndWarns(t *testing.T) {
	s := linkServer(t)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{TemplateName: "valid_email", Rules: marketingRule()})
	if out.Status != tool.StatusPreview || len(out.Rules) != 1 || out.Rules[0].Definition == nil {
		t.Fatalf("status = %q rules = %+v", out.Status, out.Rules)
	}
	if !strings.Contains(strings.Join(out.Warnings, " "), "cannot be restored") {
		t.Errorf("warnings = %v, want the irreversibility warning", out.Warnings)
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("preview sent writes: %+v", writes)
	}
}

func TestRemoveLink_RuleNotInDeploymentsIsRefusedWithoutDetach(t *testing.T) {
	s := linkServer(t)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{
		TemplateName: "valid_email",
		Rules:        []tool.RuleRef{{RuleName: "valid_email_email", JobName: "marketing_subscribers"}, {RuleName: "phone_format", JobName: "marketing_subscribers"}},
		Confirm:      true,
	})
	if out.Status != tool.StatusRefused || len(out.Problems) != 1 {
		t.Fatalf("status = %q problems = %v", out.Status, out.Problems)
	}
	if !strings.Contains(out.Problems[0], `rule "phone_format" on job "marketing_subscribers" is not linked to template "valid_email"`) {
		t.Errorf("problem = %q, want the not-linked explanation", out.Problems[0])
	}
	if got := len(s.Requests(http.MethodPost, detachPath)); got != 0 {
		t.Fatalf("detach calls = %d, want 0", got)
	}
}

func TestRemoveLink_AmbiguousRuleNeedsJobName(t *testing.T) {
	s := linkServer(t)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{TemplateName: "valid_email", Rules: []tool.RuleRef{{RuleName: "valid_email_email"}}, Confirm: true})
	if out.Status != tool.StatusRefused || len(out.Problems) != 1 || !strings.Contains(out.Problems[0], "add jobName") {
		t.Fatalf("status = %q problems = %v", out.Status, out.Problems)
	}
	if len(s.Writes()) != 0 {
		t.Fatalf("ambiguous rule sent writes: %+v", s.Writes())
	}
}

func TestRemoveLink_UnknownTemplateIsRefusedWithClosestMatches(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusNotFound, `{"message":"Rule template not found"}`)
	s.Respond("GET /rest/dq/1.0/ruleTemplates", http.StatusOK, `{"results":[{"id":"t1","ruleTemplateName":"valid_email","isSystem":false,"deployedRuleCount":3}],"total":1,"offset":0,"limit":5}`)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{TemplateName: "validemail", Rules: marketingRule(), Confirm: true})
	if out.Status != tool.StatusRefused || len(out.ClosestMatches) == 0 || out.ClosestMatches[0] != "valid_email" {
		t.Fatalf("status = %q closest = %v", out.Status, out.ClosestMatches)
	}
	if len(s.Writes()) != 0 {
		t.Fatalf("unknown template sent writes: %+v", s.Writes())
	}
}

func TestRemoveLink_Validation(t *testing.T) {
	s := linkServer(t)
	for name, input := range map[string]tool.Input{
		"no template": {Rules: marketingRule()},
		"no rules":    {TemplateName: "valid_email"},
		"blank rule":  {TemplateName: "valid_email", Rules: []tool.RuleRef{{RuleName: " "}}},
	} {
		out, _ := tool.NewTool(s.Client).Handler(t.Context(), input)
		if out.Status != tool.StatusValidationError {
			t.Errorf("%s: status = %q, want validation_error", name, out.Status)
		}
	}
}
