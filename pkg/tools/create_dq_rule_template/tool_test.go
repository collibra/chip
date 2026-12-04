package create_dq_rule_template_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	tool "github.com/collibra/chip/pkg/tools/create_dq_rule_template"
	"github.com/collibra/chip/pkg/tools/testutil"
)

const notFoundJSON = `{"message":"Rule template not found","code":"RULE_TEMPLATE_NOT_FOUND"}`

const createdJSON = `{
  "id": "0b6f3c1e-5a4d-4e8b-9a77-1c2d3e4f5a6b",
  "ruleTemplateName": "no_future_dates",
  "description": "Fails rows whose date lies in the future.",
  "sql": "SELECT * FROM {{dq-jobname}} WHERE {{column}} > CURRENT_DATE",
  "dialect": "snowflake",
  "dimensions": ["Accuracy"],
  "tolerancePercent": 2,
  "weight": 5,
  "isSystem": false,
  "deployedRuleCount": 0,
  "translations": {"bigquery": "SELECT * FROM {{dq-jobname}} WHERE {{column}} > CURRENT_DATE()"}
}`

func ptr[T any](v T) *T { return &v }

func validInput() tool.Input {
	return tool.Input{
		Name:        "no_future_dates",
		SQL:         "SELECT * FROM {{dq-jobname}} WHERE {{column}} > CURRENT_DATE",
		Dialect:     "snowflake",
		Dimensions:  []string{"Accuracy"},
		Description: "Fails rows whose date lies in the future.",
	}
}

func freeNameServer(t *testing.T) *testutil.RecordingServer {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusNotFound, notFoundJSON)
	s.Respond("POST /rest/dq/1.0/ruleTemplates", http.StatusCreated, createdJSON)
	return s
}

func TestCreate_ConfirmPostsAndReturnsID(t *testing.T) {
	s := freeNameServer(t)
	input := validInput()
	input.Weight = ptr(5)
	input.TolerancePercent = ptr(2.0)
	input.Confirm = true

	out, err := tool.NewTool(s.Client).Handler(t.Context(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Status != tool.StatusSuccess || out.Created == nil {
		t.Fatalf("status = %q (%s)", out.Status, out.Message)
	}
	if out.Created.ID != "0b6f3c1e-5a4d-4e8b-9a77-1c2d3e4f5a6b" {
		t.Errorf("id = %q", out.Created.ID)
	}
	posts := s.Requests(http.MethodPost, "/rest/dq/1.0/ruleTemplates")
	if len(posts) != 1 {
		t.Fatalf("POST count = %d, want 1", len(posts))
	}
	body := testutil.JSONBody(t, posts[0])
	if body["weight"] != float64(5) {
		t.Errorf("posted weight = %v, want 5", body["weight"])
	}
	if body["tolerancePercent"] != float64(2) {
		t.Errorf("posted tolerancePercent = %v, want 2", body["tolerancePercent"])
	}
	if body["ruleTemplateName"] != "no_future_dates" || body["dialect"] != "snowflake" {
		t.Errorf("posted body = %v", body)
	}
	if _, ok := out.Created.ServerComputed["translations"]; !ok {
		t.Errorf("serverComputed = %v, want the service's dialect translations", out.Created.ServerComputed)
	}
}

func TestCreate_WeightOmittedWhenNotGiven(t *testing.T) {
	s := freeNameServer(t)
	input := validInput()
	input.Confirm = true

	_, _ = tool.NewTool(s.Client).Handler(t.Context(), input)
	posts := s.Requests(http.MethodPost, "/rest/dq/1.0/ruleTemplates")
	if len(posts) != 1 {
		t.Fatalf("POST count = %d, want 1", len(posts))
	}
	if _, present := testutil.JSONBody(t, posts[0])["weight"]; present {
		t.Errorf("weight was posted although not given: %s", posts[0].Body)
	}
}

func TestCreate_PreviewWritesNothing(t *testing.T) {
	s := freeNameServer(t)

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), validInput())
	if out.Status != tool.StatusPreview || out.Preview == nil || out.Preview.Name != "no_future_dates" {
		t.Fatalf("status = %q, preview = %+v", out.Status, out.Preview)
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("preview sent writes: %+v", writes)
	}
}

func TestCreate_NameTakenIsRefusedNamingTheExistingTemplate(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusOK, `{
	  "id": "9d1e7c55-1111-4222-8333-444455556666",
	  "ruleTemplateName": "no_future_dates",
	  "description": "Existing check for future dates.",
	  "sql": "SELECT * FROM {{dq-jobname}} WHERE {{column}} > NOW()",
	  "dialect": "snowflake",
	  "dimensions": ["Accuracy"],
	  "isSystem": false,
	  "deployedRuleCount": 4
	}`)
	input := validInput()
	input.Confirm = true

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), input)
	if out.Status != tool.StatusRefused {
		t.Fatalf("status = %q, want refused (%s)", out.Status, out.Message)
	}
	if out.ExistingTemplate == nil || out.ExistingTemplate.Name != "no_future_dates" || out.ExistingTemplate.ID != "9d1e7c55-1111-4222-8333-444455556666" {
		t.Errorf("existingTemplate = %+v", out.ExistingTemplate)
	}
	if !strings.Contains(out.Message, `"no_future_dates"`) {
		t.Errorf("message = %q, want it to name the existing template", out.Message)
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("refusal sent writes: %+v", writes)
	}
}

func TestCreate_ConflictFromServiceIsRefused(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusNotFound, notFoundJSON)
	s.Respond("POST /rest/dq/1.0/ruleTemplates", http.StatusConflict, `{"message":"Rule template with name no_future_dates already exists"}`)
	input := validInput()
	input.Confirm = true

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), input)
	if out.Status != tool.StatusRefused || !strings.Contains(out.Message, `"no_future_dates"`) {
		t.Fatalf("status = %q, message = %q", out.Status, out.Message)
	}
}

func TestCreate_SQLRejectedReturnsDQMessage(t *testing.T) {
	s := testutil.NewRecordingServer(t)
	s.Respond("GET /rest/dq/1.0/ruleTemplates/{name}", http.StatusNotFound, notFoundJSON)
	s.Respond("POST /rest/dq/1.0/ruleTemplates", http.StatusBadRequest, `{"message":"SQL validation failed: unexpected token 'FORM' at line 1"}`)
	input := validInput()
	input.Confirm = true

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), input)
	if out.Status != tool.StatusRefused || !strings.Contains(out.Message, "unexpected token 'FORM'") {
		t.Fatalf("status = %q, message = %q; want refused carrying DQ's message", out.Status, out.Message)
	}
}

func businessRuleServer(t *testing.T) *testutil.RecordingServer {
	s := freeNameServer(t)
	s.Respond("GET /rest/2.0/assetTypes/publicId/BusinessRule", http.StatusOK, `{"id":"00000000-0000-0000-0000-000000031501","name":"Business Rule","publicId":"BusinessRule"}`)
	s.Handle("GET /rest/2.0/assets", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		name, mode := r.URL.Query().Get("name"), r.URL.Query().Get("nameMatchMode")
		switch {
		case mode == "EXACT" && name == "Valid Email Rule":
			_, _ = io.WriteString(w, `{"total":1,"results":[{"id":"7a7a7a7a-0000-4000-8000-000000000001","name":"Valid Email Rule","displayName":"Valid Email Rule","domain":{"id":"d1","name":"Business Rules"}}]}`)
		case mode == "ANYWHERE":
			_, _ = io.WriteString(w, `{"total":2,"results":[{"id":"7a7a7a7a-0000-4000-8000-000000000001","name":"Valid Email Rule","displayName":"Valid Email Rule","domain":{"id":"d1","name":"Business Rules"}},{"id":"7a7a7a7a-0000-4000-8000-000000000002","name":"Email Must Be Valid","displayName":"Email Must Be Valid","domain":{"id":"d1","name":"Business Rules"}}]}`)
		default:
			_, _ = io.WriteString(w, `{"total":0,"results":[]}`)
		}
	})
	return s
}

func TestCreate_LinksBusinessRuleByName(t *testing.T) {
	s := businessRuleServer(t)
	input := validInput()
	input.BusinessRules = []string{"Valid Email Rule"}
	input.Confirm = true

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), input)
	if out.Status != tool.StatusSuccess {
		t.Fatalf("status = %q (%s)", out.Status, out.Message)
	}
	body := testutil.JSONBody(t, s.Requests(http.MethodPost, "/rest/dq/1.0/ruleTemplates")[0])
	ids, _ := body["businessRuleAssetIds"].([]any)
	if len(ids) != 1 || ids[0] != "7a7a7a7a-0000-4000-8000-000000000001" {
		t.Errorf("businessRuleAssetIds = %v", body["businessRuleAssetIds"])
	}
}

func TestCreate_UnknownBusinessRuleIsRefusedWithClosestMatches(t *testing.T) {
	s := businessRuleServer(t)
	input := validInput()
	input.BusinessRules = []string{"Valid Emails"}
	input.Confirm = true

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), input)
	if out.Status != tool.StatusRefused {
		t.Fatalf("status = %q, want refused (%s)", out.Status, out.Message)
	}
	if !strings.Contains(out.Message, "Valid Email Rule") || !strings.Contains(out.Message, "Email Must Be Valid") {
		t.Errorf("message = %q, want the closest matches", out.Message)
	}
	if writes := s.Writes(); len(writes) != 0 {
		t.Fatalf("refusal sent writes: %+v", writes)
	}
}

func TestCreate_Validation(t *testing.T) {
	for name, mutate := range map[string]func(*tool.Input){
		"missing name":        func(i *tool.Input) { i.Name = " " },
		"missing sql":         func(i *tool.Input) { i.SQL = "" },
		"missing dialect":     func(i *tool.Input) { i.Dialect = "" },
		"missing dimensions":  func(i *tool.Input) { i.Dimensions = []string{" "} },
		"missing description": func(i *tool.Input) { i.Description = "" },
		"tolerance over 100":  func(i *tool.Input) { i.TolerancePercent = ptr(150.0) },
		"negative weight":     func(i *tool.Input) { i.Weight = ptr(-1) },
	} {
		t.Run(name, func(t *testing.T) {
			s := freeNameServer(t)
			input := validInput()
			mutate(&input)
			out, _ := tool.NewTool(s.Client).Handler(t.Context(), input)
			if out.Status != tool.StatusValidationError {
				t.Fatalf("status = %q, want validation_error", out.Status)
			}
		})
	}
}

func TestCreate_UnknownBusinessRuleUUIDIsRefused(t *testing.T) {
	s := businessRuleServer(t)
	s.Respond("GET /rest/2.0/assets/{id}", http.StatusNotFound, `{"statusCode":404,"titleMessage":"Asset not found"}`)
	input := validInput()
	input.BusinessRules = []string{"7a7a7a7a-0000-4000-8000-0000000000ff"}
	input.Confirm = true

	out, _ := tool.NewTool(s.Client).Handler(t.Context(), input)
	if out.Status != tool.StatusRefused || !strings.Contains(out.Message, "no asset has the UUID 7a7a7a7a-0000-4000-8000-0000000000ff") {
		t.Fatalf("status = %q message = %q", out.Status, out.Message)
	}
	if len(s.Writes()) != 0 {
		t.Fatalf("refusal sent writes: %+v", s.Writes())
	}
}
