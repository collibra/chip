package chip

import (
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"
)

// Exported for the external chip_test package. answer_schema_test.go has to live there
// rather than in package chip, because it needs pkg/clients — and pkg/clients imports
// pkg/chip for the context helpers, so an in-package test importing it is a cycle.

// BuildSchemaForTest exposes buildSchema.
func BuildSchemaForTest[T any](typeSchemas map[reflect.Type]*jsonschema.Schema) *jsonschema.Schema {
	return buildSchema[T](typeSchemas)
}

// NormalizeNilCollectionsForTest exposes normalizeNilCollections.
func NormalizeNilCollectionsForTest(value reflect.Value) {
	normalizeNilCollections(value)
}
