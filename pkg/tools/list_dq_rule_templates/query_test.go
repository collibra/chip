package list_dq_rule_templates_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/collibra/chip/pkg/tools/list_dq_rule_templates"
	"github.com/collibra/chip/pkg/tools/testutil"
)

const libraryJSON = `{
  "results": [
    {"id": "t1", "ruleTemplateName": "not_null", "description": "Fails rows where the column is empty.", "dimensions": ["Completeness"], "isSystem": true, "deployedRuleCount": 12},
    {"id": "t2", "ruleTemplateName": "valid_email", "description": "Fails rows whose value is not a well-formed email address.", "dimensions": ["Validity"], "isSystem": false, "deployedRuleCount": 3},
    {"id": "t3", "ruleTemplateName": "row_count_floor", "description": "Fails when the table has fewer rows than expected.", "dimensions": ["Completeness", "Volume"], "isSystem": false, "deployedRuleCount": 0},
    {"id": "t4", "ruleTemplateName": "no_future_dates", "description": "Fails rows whose date lies in the future.", "dimensions": ["Accuracy"], "isSystem": false, "deployedRuleCount": 1}
  ],
  "total": 4, "offset": 0, "limit": 1000
}`

func libraryServer(t *testing.T) *testutil.RecordingServer {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates", http.StatusOK, libraryJSON)
	return s
}

func TestList_ReturnsDeployedRuleCountPerTemplate(t *testing.T) {
	s := libraryServer(t)

	out, _ := list_dq_rule_templates.NewTool(s.Client).Handler(t.Context(), list_dq_rule_templates.Input{})
	if out.Status != list_dq_rule_templates.StatusSuccess || len(out.Templates) != 4 {
		t.Fatalf("status = %q, templates = %d (%s)", out.Status, len(out.Templates), out.Message)
	}
	want := map[string]int64{"not_null": 12, "valid_email": 3, "row_count_floor": 0, "no_future_dates": 1}
	for _, template := range out.Templates {
		if template.DeployedRuleCount != want[template.Name] {
			t.Errorf("%s deployedRuleCount = %d, want %d", template.Name, template.DeployedRuleCount, want[template.Name])
		}
	}
}

func TestList_QueryFiltersByPurpose(t *testing.T) {
	s := libraryServer(t)

	out, _ := list_dq_rule_templates.NewTool(s.Client).Handler(t.Context(), list_dq_rule_templates.Input{Query: "What completeness templates do we have?"})
	if out.Status != list_dq_rule_templates.StatusSuccess {
		t.Fatalf("status = %q (%s)", out.Status, out.Message)
	}
	var names []string
	for _, template := range out.Templates {
		names = append(names, template.Name)
	}
	if strings.Join(names, ",") != "not_null,row_count_floor" || out.Total != 2 {
		t.Fatalf("templates = %v (total %d), want not_null,row_count_floor (total 2)", names, out.Total)
	}
}

func TestList_QueryMatchesDescriptionWords(t *testing.T) {
	s := libraryServer(t)

	out, _ := list_dq_rule_templates.NewTool(s.Client).Handler(t.Context(), list_dq_rule_templates.Input{Query: "email address"})
	if len(out.Templates) != 1 || out.Templates[0].Name != "valid_email" {
		t.Fatalf("templates = %+v, want only valid_email", out.Templates)
	}
}

func TestList_QueryPagesTheMatches(t *testing.T) {
	s := libraryServer(t)

	out, _ := list_dq_rule_templates.NewTool(s.Client).Handler(t.Context(), list_dq_rule_templates.Input{Query: "completeness", Offset: 1, Limit: 1})
	if len(out.Templates) != 1 || out.Templates[0].Name != "row_count_floor" || out.Total != 2 {
		t.Fatalf("templates = %+v total %d, want row_count_floor of 2", out.Templates, out.Total)
	}
}

func TestList_WithoutQueryKeepsServerPaging(t *testing.T) {
	s := libraryServer(t)

	_, _ = list_dq_rule_templates.NewTool(s.Client).Handler(t.Context(), list_dq_rule_templates.Input{Offset: 5, Limit: 10})
	requests := s.Requests(http.MethodGet, "/rest/dq/1.0/ruleTemplates")
	if len(requests) != 1 || !strings.Contains(requests[0].Query, "offset=5") || !strings.Contains(requests[0].Query, "limit=10") {
		t.Fatalf("requests = %+v, want one call carrying offset=5&limit=10", requests)
	}
}

func TestList_QueryIgnoresSingleLetterWords(t *testing.T) {
	s := libraryServer(t)

	out, _ := list_dq_rule_templates.NewTool(s.Client).Handler(t.Context(), list_dq_rule_templates.Input{Query: "email's format"})
	if len(out.Templates) != 0 {
		t.Fatalf("templates = %+v, want none: 'format' matches nothing and the stray 's' must not match everything", out.Templates)
	}
	out, _ = list_dq_rule_templates.NewTool(s.Client).Handler(t.Context(), list_dq_rule_templates.Input{Query: "email's"})
	if len(out.Templates) != 1 || out.Templates[0].Name != "valid_email" {
		t.Fatalf("templates = %+v, want only valid_email", out.Templates)
	}
}

func TestList_QueryReportsATruncatedScan(t *testing.T) {
	rows := make([]string, 0, 1000)
	for i := 0; i < 1000; i++ {
		rows = append(rows, fmt.Sprintf(`{"id":"t%d","ruleTemplateName":"tmpl_%d","description":"Generic check.","dimensions":["Validity"],"isSystem":false,"deployedRuleCount":0}`, i, i))
	}
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates", http.StatusOK, `{"results":[`+strings.Join(rows, ",")+`],"total":20000,"offset":0,"limit":1000}`)

	out, _ := list_dq_rule_templates.NewTool(s.Client).Handler(t.Context(), list_dq_rule_templates.Input{Query: "completeness"})
	if !strings.Contains(out.Message, "searched only the first 10000 templates") {
		t.Fatalf("message = %q, want a truncation note", out.Message)
	}
	if got := len(s.Requests(http.MethodGet, "/rest/dq/1.0/ruleTemplates")); got != 10 {
		t.Errorf("pages read = %d, want 10", got)
	}
}
