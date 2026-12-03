package internal

import (
	"reflect"
	"strings"
	"testing"

	highbase "github.com/pb33f/libopenapi/datamodel/high/base"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
	"github.com/pb33f/libopenapi/orderedmap"
	"go.yaml.in/yaml/v4"
)

type canonicalTypeNameFixture struct{}

func TestInternal_CanonicalTypeName(t *testing.T) {
	cases := []struct {
		name string
		got  func() string
		want string
	}{
		{
			name: "named type",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[v3.Document]()) },
			want: "github.com.pb33f.libopenapi.datamodel.high.v3.Document",
		},
		{
			name: "pointer",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[*v3.Document]()) },
			want: "github.com.pb33f.libopenapi.datamodel.high.v3.Document",
		},
		{
			name: "double pointer",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[**v3.Document]()) },
			want: "github.com.pb33f.libopenapi.datamodel.high.v3.Document",
		},
		{
			name: "local unexported type",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[canonicalTypeNameFixture]()) },
			want: "github.com.humbornjo.mizu.mizuoai.internal.canonicalTypeNameFixture",
		},
		{
			name: "builtin",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[string]()) },
			want: "string",
		},
		{
			name: "slice",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[[]string]()) },
			want: "_string",
		},
		{
			name: "map",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[map[string]int]()) },
			want: "map_string_int",
		},
		{
			name: "anonymous struct",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[struct{ X int }]()) },
			want: "struct_X_int",
		},
		{
			name: "generic instantiation",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[orderedmap.Map[string, any]]()) },
			want: "github.com.pb33f.libopenapi.orderedmap.Map_string_interface",
		},
		{
			// reflect reports the defining package: go-yaml v4 defines Node in internal/libyaml and aliases it in the root
			// package.
			name: "aliased type",
			got:  func() string { return CanonicalTypeName(reflect.TypeFor[yaml.Node]()) },
			want: "go.yaml.in.yaml.v4.internal.libyaml.Node",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInternal_MergeDocumentImmutable(t *testing.T) {
	baseDoc := &v3.Document{
		Components: &v3.Components{
			Schemas: orderedmap.ToOrderedMap(map[string]*highbase.SchemaProxy{
				"BaseOnly": highbase.CreateSchemaProxy(&highbase.Schema{Type: []string{"string"}}),
			}),
		},
		Webhooks: orderedmap.ToOrderedMap(map[string]*v3.PathItem{
			"baseHook": {},
		}),
	}
	overrideDoc := &v3.Document{
		Components: &v3.Components{
			Schemas: orderedmap.ToOrderedMap(map[string]*highbase.SchemaProxy{
				"OverrideOnly": highbase.CreateSchemaProxy(&highbase.Schema{Type: []string{"integer"}}),
			}),
		},
		Webhooks: orderedmap.ToOrderedMap(map[string]*v3.PathItem{
			"overrideHook": {},
		}),
	}

	merged := MergeDocument(baseDoc, overrideDoc)
	if merged.Components.Schemas.Len() != 2 {
		t.Fatalf("merged schemas len = %d, want 2", merged.Components.Schemas.Len())
	}
	if merged.Webhooks.Len() != 2 {
		t.Fatalf("merged webhooks len = %d, want 2", merged.Webhooks.Len())
	}

	// Mutating merged must not affect baseDoc or overrideDoc.
	merged.Components.Schemas.Delete("BaseOnly")
	merged.Components.Schemas.Set("Extra", highbase.CreateSchemaProxy(&highbase.Schema{Type: []string{"boolean"}}))
	merged.Webhooks.Delete("baseHook")

	if baseDoc.Components.Schemas.Len() != 1 {
		t.Fatalf("base schemas mutated: len = %d, want 1", baseDoc.Components.Schemas.Len())
	}
	if _, ok := baseDoc.Components.Schemas.Get("BaseOnly"); !ok {
		t.Fatalf("base schema BaseOnly missing after merge")
	}
	if overrideDoc.Components.Schemas.Len() != 1 {
		t.Fatalf("override schemas mutated: len = %d, want 1", overrideDoc.Components.Schemas.Len())
	}
	if baseDoc.Webhooks.Len() != 1 {
		t.Fatalf("base webhooks mutated: len = %d, want 1", baseDoc.Webhooks.Len())
	}
	if overrideDoc.Webhooks.Len() != 1 {
		t.Fatalf("override webhooks mutated: len = %d, want 1", overrideDoc.Webhooks.Len())
	}
}

func TestInternal_RenameSchemasSubpathAndSwap(t *testing.T) {
	raw := `
openapi: 3.1.0
paths:
  /test:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/Alpha/properties/id'
components:
  schemas:
    Alpha:
      type: object
      properties:
        id: {type: string}
        peer:
          $ref: '#/components/schemas/Beta'
    Beta:
      type: object
      properties:
        peer:
          $ref: '#/components/schemas/Alpha'
`
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	err := RenameSchemas(doc.Content[0], nil, func(name string) string {
		switch name {
		case "Alpha":
			return "Beta"
		case "Beta":
			return "Alpha"
		default:
			return name
		}
	})
	if err != nil {
		t.Fatalf("RenameSchemas: %v", err)
	}
	out, err := yaml.Marshal(doc.Content[0])
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := string(out)
	if !strings.Contains(text, "#/components/schemas/Beta/properties/id") {
		t.Fatalf("expected subpath ref to be rewritten to Beta, got:\n%s", text)
	}
}
