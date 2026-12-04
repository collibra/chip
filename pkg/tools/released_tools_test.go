package tools_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/collibra/chip/pkg/chip"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// releasedToolContract is the part of a released tool's surface that clients
// depend on. Changes may only add: an optional input or a new output field.
type releasedToolContract struct {
	name           string
	requiredInputs []string
	// outputFields are dotted paths into the output schema; "a[].b" descends
	// into the items of array a.
	outputFields []string
}

var releasedDataQualityTemplateTools = []releasedToolContract{
	{
		name:           "get_data_quality_rule_template",
		requiredInputs: []string{"ruleTemplateName"},
		outputFields: []string{
			"status", "message", "template",
			"template.id", "template.ruleTemplateName", "template.description", "template.sql", "template.dialect",
			"template.dimensions", "template.tolerance", "template.isSystem", "template.deployedRuleCount",
		},
	},
	{
		name:           "list_data_quality_rule_templates",
		requiredInputs: []string{},
		outputFields: []string{
			"status", "message", "total", "templates",
			"templates[].ruleTemplateName", "templates[].description", "templates[].sql", "templates[].dimensions",
			"templates[].tolerance", "templates[].isSystem",
		},
	},
}

// TestReleasedDataQualityTemplateToolsKeepTheirContract fails the build when a
// released rule template tool is renamed, gains or loses a required input, or
// drops an output field.
func TestReleasedDataQualityTemplateToolsKeepTheirContract(t *testing.T) {
	tools := listTools(t, &chip.ServerToolConfig{DataQuality: true})
	for _, contract := range releasedDataQualityTemplateTools {
		t.Run(contract.name, func(t *testing.T) {
			i := slices.IndexFunc(tools, func(tool *mcp.Tool) bool { return tool.Name == contract.name })
			if i < 0 {
				t.Fatalf("released tool %q is no longer registered under that name", contract.name)
			}
			input := schemaOf(t, tools[i].InputSchema)
			required := stringsOf(input["required"])
			slices.Sort(required)
			want := slices.Clone(contract.requiredInputs)
			slices.Sort(want)
			if !slices.Equal(required, want) {
				t.Errorf("required inputs = %v, want exactly %v", required, want)
			}
			output := schemaOf(t, tools[i].OutputSchema)
			for _, field := range contract.outputFields {
				if !hasField(output, field) {
					t.Errorf("output field %q was removed", field)
				}
			}
		})
	}
}

func schemaOf(t *testing.T, schema any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode schema: %v", err)
	}
	return decoded
}

func stringsOf(value any) []string {
	items, _ := value.([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// hasField walks a dotted path through object properties and array items.
func hasField(schema map[string]any, path string) bool {
	current := schema
	for _, segment := range strings.Split(path, ".") {
		name, isArray := strings.CutSuffix(segment, "[]")
		properties, _ := current["properties"].(map[string]any)
		next, ok := properties[name].(map[string]any)
		if !ok {
			return false
		}
		if isArray {
			if next, ok = next["items"].(map[string]any); !ok {
				return false
			}
		}
		current = next
	}
	return true
}
