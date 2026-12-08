package clients

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/collibra/chip/pkg/tools/testutil"
)

const describedAssetID = "019c491e-aa95-714f-812f-9aa730f9a53e"

func TestFetchDescription_FiltersOnTheDefinitionType(t *testing.T) {
	var query map[string][]string
	server := serveAttributes(t, func(r *http.Request) string {
		query = r.URL.Query()
		return `{"total":1,"offset":0,"limit":0,"results":[{"id":"a1","value":"One row per customer."}]}`
	})

	got := FetchDescription(t.Context(), testutil.NewClient(server), describedAssetID)

	if got != "One row per customer." {
		t.Fatalf("description = %q, want the Definition", got)
	}
	if ids := query["typeIds"]; len(ids) != 1 || ids[0] != DefinitionAttributeTypeID {
		t.Fatalf("typeIds = %v, want [%s]; query was %v", ids, DefinitionAttributeTypeID, query)
	}
	if _, sent := query["attributeTypeId"]; sent {
		t.Fatalf("sent attributeTypeId, which the attributes API ignores; query was %v", query)
	}
}

func TestGetAssetAttributes_DecodesNumericAndBooleanValues(t *testing.T) {
	server := serveAttributes(t, func(*http.Request) string {
		return `{"total":3,"offset":0,"limit":0,"results":[
			{"id":"a1","value":42},
			{"id":"a2","value":true},
			{"id":"a3","value":"One row per customer."}]}`
	})

	response, err := GetAssetAttributes(t.Context(), testutil.NewClient(server), describedAssetID, DefinitionAttributeTypeID)
	if err != nil {
		t.Fatalf("GetAssetAttributes: %v", err)
	}

	want := []string{"42", "true", "One row per customer."}
	for i, result := range response.Results {
		if result.Value != want[i] {
			t.Errorf("results[%d].value = %q, want %q", i, result.Value, want[i])
		}
	}
}

func serveAttributes(t *testing.T, answer func(*http.Request) string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rest/2.0/attributes", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(answer(r)))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}
