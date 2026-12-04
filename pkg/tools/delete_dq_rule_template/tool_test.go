package delete_dq_rule_template_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	tool "github.com/collibra/chip/pkg/tools/delete_dq_rule_template"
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
  "deployedRuleCount": 2
}`

const deploymentsJSON = `{"results":[
  {"jobName":"marketing_subscribers","deployedRuleName":"valid_email_email","columnName":"email","lastRunStatus":"PASSED"},
  {"jobName":"crm_contacts","deployedRuleName":"valid_email_work_email","columnName":"work_email"}
],"total":2,"offset":0,"limit":2}`

const templatePath = "/rest/dq/1.0/ruleTemplates/valid_email"

func templateServer(t *testing.T, templateJSON, deployments string) *testutil.RecordingServer {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, templateJSON)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}/deployments", http.StatusOK, deployments)
	s.Respond("POST /rest/dq/1.0/ruleTemplates/{name}/detach", http.StatusNoContent, "")
	s.Respond("DELETE /rest/dq/1.0/ruleTemplates/{name}", http.StatusNoContent, "")
	return s
}

func TestDelete_DeployedRulesWithDefaultRefuseDeletesNothing(t *testing.T) {
	s := templateServer(t, validEmailJSON, deploymentsJSON)

	out, err := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", Confirm: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Status != tool.StatusRefused || out.TemplateDeleted {
		t.Fatalf("status = %q deleted = %v (%s)", out.Status, out.TemplateDeleted, out.Message)
	}
	if out.DeployedRuleCount != 2 || len(out.Rules) != 2 || out.Rules[0].RuleName != "valid_email_email" || out.Rules[1].JobName != "crm_contacts" {
		t.Fatalf("count = %d rules = %+v", out.DeployedRuleCount, out.Rules)
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("refusal sent writes: %+v", writes)
	}
}

func TestDelete_KeepPreviewShowsFatesAndWritesNothing(t *testing.T) {
	s := templateServer(t, validEmailJSON, deploymentsJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", DeployedRules: "keep"})
	if out.Status != tool.StatusPreview || out.Template == nil || out.Template.Name != "valid_email" {
		t.Fatalf("status = %q template = %+v", out.Status, out.Template)
	}
	for _, rule := range out.Rules {
		if rule.Fate != tool.FateStandalone {
			t.Errorf("rule %+v, want fate standalone", rule)
		}
	}
	if !strings.Contains(strings.Join(out.Warnings, " "), "standalone") {
		t.Errorf("warnings = %v", out.Warnings)
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("preview sent writes: %+v", writes)
	}
}

func TestDelete_KeepDetachesEachRuleThenDeletes(t *testing.T) {
	s := templateServer(t, validEmailJSON, deploymentsJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", DeployedRules: "keep", Confirm: true})
	if out.Status != tool.StatusSuccess || !out.TemplateDeleted {
		t.Fatalf("status = %q deleted = %v (%s)", out.Status, out.TemplateDeleted, out.Message)
	}
	writes := s.Writes()
	if len(writes) != 3 {
		t.Fatalf("writes = %+v, want 2 detaches then 1 delete", writes)
	}
	for i, want := range []string{"valid_email_email", "valid_email_work_email"} {
		if writes[i].Method != http.MethodPost || writes[i].Path != templatePath+"/detach" {
			t.Fatalf("write %d = %+v, want a detach", i, writes[i])
		}
		if body := testutil.JSONBody(t, writes[i]); body["deployedRuleName"] != want {
			t.Errorf("detach %d body = %v, want rule %q", i, body, want)
		}
	}
	if writes[2].Method != http.MethodDelete || writes[2].Path != templatePath || writes[2].Query != "deleteDeployments=false" {
		t.Errorf("last write = %+v, want DELETE with deleteDeployments=false", writes[2])
	}
	for _, rule := range out.Rules {
		if rule.Fate != tool.FateStandalone {
			t.Errorf("rule %+v, want standalone", rule)
		}
	}
}

func TestDelete_KeepLeavesTemplateWhenADetachFails(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, validEmailJSON)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}/deployments", http.StatusOK, deploymentsJSON)
	s.Respond("POST /rest/dq/1.0/ruleTemplates/{name}/detach", http.StatusForbidden, `{"message":"Access denied"}`)
	s.Respond("DELETE /rest/dq/1.0/ruleTemplates/{name}", http.StatusNoContent, "")

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", DeployedRules: "keep", Confirm: true})
	if out.Status != tool.StatusPartial || out.TemplateDeleted {
		t.Fatalf("status = %q deleted = %v", out.Status, out.TemplateDeleted)
	}
	if got := len(s.Requests(http.MethodDelete, templatePath)); got != 0 {
		t.Fatalf("DELETE sent %d times, want 0 after a failed detach", got)
	}
}

func TestDelete_DeleteModeDeletesWithDeployments(t *testing.T) {
	s := templateServer(t, validEmailJSON, deploymentsJSON)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", DeployedRules: "delete", Confirm: true})
	deletes := s.Requests(http.MethodDelete, templatePath)
	if len(deletes) != 1 || deletes[0].Query != "deleteDeployments=true" {
		t.Fatalf("deletes = %+v, want one with deleteDeployments=true", deletes)
	}
	if len(s.Requests(http.MethodPost, templatePath+"/detach")) != 0 {
		t.Errorf("delete mode should not detach")
	}
	if out.Status != tool.StatusSuccess || !out.TemplateDeleted || out.Rules[0].Fate != tool.FateDeleted {
		t.Fatalf("status = %q deleted = %v rules = %+v", out.Status, out.TemplateDeleted, out.Rules)
	}
}

func TestDelete_NoDeploymentsDeletesWithRefuseDefault(t *testing.T) {
	s := templateServer(t, validEmailJSON, `{"results":[],"total":0}`)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", Confirm: true})
	if out.Status != tool.StatusSuccess || !out.TemplateDeleted {
		t.Fatalf("status = %q deleted = %v (%s)", out.Status, out.TemplateDeleted, out.Message)
	}
}

func TestDelete_MissingTemplateIsNeverReportedDeleted(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusNotFound, `{"message":"Rule template not found"}`)
	s.Respond("GET /rest/dq/1.0/ruleTemplates", http.StatusOK, `{"results":[],"total":0,"offset":0,"limit":5}`)
	// DQ's DELETE answers success for a template that does not exist.
	s.Respond("DELETE /rest/dq/1.0/ruleTemplates/{name}", http.StatusNoContent, "")

	for _, mode := range []string{"", "delete", "keep"} {
		out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "ghost_template", DeployedRules: mode, Confirm: true})
		if out.Status != tool.StatusNotFound || out.TemplateDeleted {
			t.Errorf("mode %q: status = %q deleted = %v, want not_found", mode, out.Status, out.TemplateDeleted)
		}
		if !strings.Contains(out.Message, "does not exist") || strings.Contains(strings.ToLower(out.Message), "deleted rule template") {
			t.Errorf("mode %q: message = %q", mode, out.Message)
		}
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("missing template sent writes: %+v", writes)
	}
}

func TestDelete_BuiltInTemplateIsRefusedWithoutWrite(t *testing.T) {
	s := templateServer(t, `{"id":"sys-1","ruleTemplateName":"not_null","description":"Built-in null check.","dimensions":["Completeness"],"isSystem":true,"deployedRuleCount":0}`, `{"results":[],"total":0}`)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "not_null", DeployedRules: "delete", Confirm: true})
	if out.Status != tool.StatusRefused || out.TemplateDeleted {
		t.Fatalf("status = %q deleted = %v", out.Status, out.TemplateDeleted)
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("refusal sent writes: %+v", writes)
	}
}

func TestDelete_InvalidMode(t *testing.T) {
	s := templateServer(t, validEmailJSON, deploymentsJSON)
	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", DeployedRules: "cascade"})
	if out.Status != tool.StatusValidationError {
		t.Fatalf("status = %q, want validation_error", out.Status)
	}
}

func TestDelete_KeepIsNotBlockedByAnAlreadyUnlinkedRule(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, validEmailJSON)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}/deployments", http.StatusOK, deploymentsJSON)
	s.Handle("POST /rest/dq/1.0/ruleTemplates/{name}/detach", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"valid_email_email"`) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"message":"Rule is not from template","code":"RULE_NOT_FROM_TEMPLATE"}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	s.Respond("DELETE /rest/dq/1.0/ruleTemplates/{name}", http.StatusNoContent, "")

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), tool.Input{Name: "valid_email", DeployedRules: "keep", Confirm: true})
	deletes := s.Requests(http.MethodDelete, templatePath)
	if len(deletes) != 1 || deletes[0].Query != "deleteDeployments=false" {
		t.Fatalf("deletes = %+v, want one with deleteDeployments=false", deletes)
	}
	if out.Status != tool.StatusSuccess || !out.TemplateDeleted {
		t.Fatalf("status = %q deleted = %v (%s)", out.Status, out.TemplateDeleted, out.Message)
	}
	if out.Rules[0].Fate != tool.FateUnlinked || out.Rules[1].Fate != tool.FateStandalone {
		t.Errorf("rules = %+v, want already_unlinked then standalone", out.Rules)
	}
}
