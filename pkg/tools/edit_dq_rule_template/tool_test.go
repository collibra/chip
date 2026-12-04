package edit_dq_rule_template_test

import (
	"net/http"
	"strings"
	"testing"

	tool "github.com/collibra/chip/pkg/tools/edit_dq_rule_template"
	"github.com/collibra/chip/pkg/tools/testutil"
)

const validEmailJSON = `{
  "id": "6f1c2a9e-0000-4000-8000-000000000001",
  "ruleTemplateName": "valid_email",
  "description": "Fails rows whose value is not a well-formed email address.",
  "sql": "SELECT * FROM {{dq-jobname}} WHERE NOT REGEXP_LIKE({{column}}, '^[^@]+@[^@]+$')",
  "dialect": "snowflake",
  "dimensions": ["Validity"],
  "tolerancePercent": 1,
  "weight": 3,
  "isSystem": false,
  "deployedRuleCount": 2
}`

const deploymentsJSON = `{"results":[
  {"jobName":"marketing_subscribers","deployedRuleName":"valid_email_email","columnName":"email","lastRunStatus":"PASSED"},
  {"jobName":"crm_contacts","deployedRuleName":"valid_email_work_email","columnName":"work_email","lastRunStatus":"BREAKING"}
],"total":2,"offset":0,"limit":2}`

const updateResultJSON = `{
  "ruleTemplate": {
    "id": "6f1c2a9e-0000-4000-8000-000000000001",
    "ruleTemplateName": "valid_email",
    "description": "Fails rows whose value is not a well-formed email address.",
    "sql": "SELECT * FROM {{dq-jobname}} WHERE NOT REGEXP_LIKE({{column}}, '^[^@]+@[^@]+$')",
    "dialect": "snowflake",
    "dimensions": ["Validity"],
    "tolerancePercent": 2,
    "weight": 3,
    "isSystem": false,
    "deployedRuleCount": 2
  },
  "deployments": [
    {"jobName":"marketing_subscribers","columnName":"email","deployedRuleName":"valid_email_email","status":"DEPLOYED"},
    {"jobName":"crm_contacts","columnName":"work_email","deployedRuleName":"valid_email_work_email","status":"SKIPPED","reason":"Template SQL cannot be translated to dialect oracle"}
  ]
}`

func ptr[T any](v T) *T { return &v }

func templateServer(t *testing.T, templateJSON string) *testutil.RecordingServer {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, templateJSON)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}/deployments", http.StatusOK, deploymentsJSON)
	s.Respond("PUT /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, updateResultJSON)
	return s
}

func TestEdit_PreviewSendsNoPutAndListsAffectedRules(t *testing.T) {
	s := templateServer(t, validEmailJSON)

	out, err := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", TolerancePercent: ptr(2.0)})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Status != tool.StatusPreview || out.Preview == nil {
		t.Fatalf("status = %q (%s)", out.Status, out.Message)
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("preview sent writes: %+v", writes)
	}
	if out.Preview.AffectedRuleCount != 2 || len(out.Preview.AffectedRules) != 2 {
		t.Fatalf("affected = %d / %+v, want 2 rules", out.Preview.AffectedRuleCount, out.Preview.AffectedRules)
	}
	if out.Preview.AffectedRules[0].JobName != "marketing_subscribers" || out.Preview.AffectedRules[0].RuleName != "valid_email_email" {
		t.Errorf("first affected rule = %+v", out.Preview.AffectedRules[0])
	}
	if strings.Join(out.Preview.ChangedFields, ",") != "tolerancePercent" {
		t.Errorf("changedFields = %v", out.Preview.ChangedFields)
	}
	if *out.Preview.Template.TolerancePercent != 2 || out.Preview.Template.SQL == "" || *out.Preview.Template.Weight != 3 {
		t.Errorf("merged template = %+v, want the stored fields kept and tolerance changed", out.Preview.Template)
	}
	if !strings.Contains(strings.Join(out.Preview.Warnings, " "), "Every rule deployed from this template changes") {
		t.Errorf("warnings = %v, want the all-rules warning", out.Preview.Warnings)
	}
}

func TestEdit_WeightPreviewWarnsAboutOverwrite(t *testing.T) {
	s := templateServer(t, validEmailJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", Weight: ptr(8)})
	if out.Status != tool.StatusPreview {
		t.Fatalf("status = %q (%s)", out.Status, out.Message)
	}
	joined := strings.Join(out.Preview.Warnings, " ")
	if !strings.Contains(joined, "overwrites the weight on each deployed rule") || !strings.Contains(joined, "recalculates their past weighted scores") {
		t.Errorf("warnings = %v, want the weight overwrite warning", out.Preview.Warnings)
	}
	if len(s.Writes()) != 0 {
		t.Fatalf("preview sent writes: %+v", s.Writes())
	}
}

func TestEdit_NoWeightChangeNoWeightWarning(t *testing.T) {
	s := templateServer(t, validEmailJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", Description: "New description."})
	if strings.Contains(strings.Join(out.Preview.Warnings, " "), "weight") {
		t.Errorf("warnings = %v, want no weight warning when weight is unchanged", out.Preview.Warnings)
	}
}

func TestEdit_ConfirmPutsAndReportsEachRule(t *testing.T) {
	s := templateServer(t, validEmailJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", TolerancePercent: ptr(2.0), Confirm: true})
	puts := s.Requests(http.MethodPut, "/rest/dq/1.0/ruleTemplates/valid_email")
	if len(puts) != 1 {
		t.Fatalf("PUT count = %d, want 1", len(puts))
	}
	body := testutil.JSONBody(t, puts[0])
	if body["tolerancePercent"] != float64(2) || body["sql"] == "" || body["weight"] != float64(3) || body["ruleTemplateName"] != "valid_email" {
		t.Errorf("PUT body = %v, want the full merged template", body)
	}
	if out.Status != tool.StatusPartial || out.Updated != 1 || out.Skipped != 1 || len(out.Rules) != 2 {
		t.Fatalf("status = %q updated=%d skipped=%d rules=%+v", out.Status, out.Updated, out.Skipped, out.Rules)
	}
	byRule := map[string]tool.RuleOutcome{}
	for _, rule := range out.Rules {
		byRule[rule.RuleName] = rule
	}
	if byRule["valid_email_email"].Outcome != tool.OutcomeUpdated {
		t.Errorf("valid_email_email = %+v, want updated", byRule["valid_email_email"])
	}
	skipped := byRule["valid_email_work_email"]
	if skipped.Outcome != tool.OutcomeSkipped || !strings.Contains(skipped.Reason, "cannot be translated") {
		t.Errorf("valid_email_work_email = %+v, want skipped with reason", skipped)
	}
}

func TestEdit_BuiltInTemplateIsRefusedWithoutWrite(t *testing.T) {
	s := templateServer(t, `{"id":"sys-1","ruleTemplateName":"not_null","description":"Built-in null check.","sql":"SELECT * FROM {{dq-jobname}} WHERE {{column}} IS NULL","dialect":"snowflake","dimensions":["Completeness"],"isSystem":true,"deployedRuleCount":40}`)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "not_null", Description: "Changed.", Confirm: true})
	if out.Status != tool.StatusRefused || !strings.Contains(out.Guidance, "create_data_quality_rule_template") {
		t.Fatalf("status = %q guidance = %q, want refused suggesting a custom copy", out.Status, out.Guidance)
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("refusal sent writes: %+v", writes)
	}
}

func TestEdit_UnknownTemplateIsRefusedWithClosestMatches(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusNotFound, `{"message":"Rule template not found"}`)
	s.Respond("GET /rest/dq/1.0/ruleTemplates", http.StatusOK, `{"results":[{"id":"t1","ruleTemplateName":"valid_email","isSystem":false,"deployedRuleCount":2}],"total":1,"offset":0,"limit":5}`)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_mail", Description: "x", Confirm: true})
	if out.Status != tool.StatusRefused || len(out.ClosestMatches) != 1 || out.ClosestMatches[0] != "valid_email" {
		t.Fatalf("status = %q closest = %v (%s)", out.Status, out.ClosestMatches, out.Message)
	}
	if len(s.Writes()) != 0 {
		t.Fatalf("refusal sent writes: %+v", s.Writes())
	}
}

func TestEdit_NewNameTakenIsRefused(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/valid_email", http.StatusOK, validEmailJSON)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/email_format", http.StatusOK, `{"id":"other-1","ruleTemplateName":"email_format","isSystem":false,"deployedRuleCount":0}`)
	s.Respond("PUT /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, updateResultJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", NewName: "email_format", Confirm: true})
	if out.Status != tool.StatusRefused || !strings.Contains(out.Message, `"email_format"`) {
		t.Fatalf("status = %q message = %q", out.Status, out.Message)
	}
	if len(s.Writes()) != 0 {
		t.Fatalf("refusal sent writes: %+v", s.Writes())
	}
}

func TestEdit_RenameSendsNewNameInBodyAndOldNameInPath(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/valid_email", http.StatusOK, validEmailJSON)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/email_format", http.StatusNotFound, `{"message":"Rule template not found"}`)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/valid_email/deployments", http.StatusOK, deploymentsJSON)
	s.Respond("PUT /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, updateResultJSON)

	_, _ = tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", NewName: "email_format", Confirm: true})
	puts := s.Requests(http.MethodPut, "/rest/dq/1.0/ruleTemplates/valid_email")
	if len(puts) != 1 || testutil.JSONBody(t, puts[0])["ruleTemplateName"] != "email_format" {
		t.Fatalf("PUTs = %+v, want one to the old name carrying the new name", puts)
	}
}

func TestEdit_NoChangeIsValidationError(t *testing.T) {
	s := templateServer(t, validEmailJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", Weight: ptr(3)})
	if out.Status != tool.StatusValidationError {
		t.Fatalf("status = %q, want validation_error for a no-op edit", out.Status)
	}
}

const countToleranceJSON = `{
  "id": "6f1c2a9e-0000-4000-8000-000000000002",
  "ruleTemplateName": "valid_email",
  "description": "Fails rows whose value is not a well-formed email address.",
  "sql": "SELECT * FROM {{dq-jobname}} WHERE NOT REGEXP_LIKE({{column}}, '^[^@]+@[^@]+$')",
  "dialect": "snowflake",
  "dimensions": ["Validity"],
  "tolerance": 5,
  "isSystem": false,
  "deployedRuleCount": 2
}`

func TestEdit_CountToleranceWithoutPercentIsNotSilentlyCleared(t *testing.T) {
	s := templateServer(t, countToleranceJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", Description: "Renamed description.", Confirm: true})
	if out.Status != tool.StatusValidationError || !strings.Contains(out.Message, "tolerancePercent") {
		t.Fatalf("status = %q message = %q, want a validation error asking for tolerancePercent", out.Status, out.Message)
	}
	if got := len(s.Requests(http.MethodPut, "/rest/dq/1.0/ruleTemplates/valid_email")); got != 0 {
		t.Fatalf("PUT sent %d times, want 0", got)
	}
}

func TestEdit_CountToleranceWithExplicitPercentProceeds(t *testing.T) {
	s := templateServer(t, countToleranceJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", Description: "Renamed description.", TolerancePercent: ptr(1.0)})
	if out.Status != tool.StatusPreview {
		t.Fatalf("status = %q (%s), want preview", out.Status, out.Message)
	}
	if !strings.Contains(strings.Join(out.Preview.Warnings, " "), "no weight") {
		t.Errorf("warnings = %v, want a note that the template read back no weight", out.Preview.Warnings)
	}
}
