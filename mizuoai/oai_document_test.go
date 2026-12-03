package mizuoai_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/humbornjo/mizu"
	"github.com/humbornjo/mizu/mizuoai"
	"github.com/pb33f/libopenapi/datamodel/high/base"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
	"github.com/pb33f/libopenapi/orderedmap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v4"
)

type TestPatchedModel struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

type TestEmptyInput struct{}

// canonicalName mirrors internal.CanonicalTypeName for the test package:
// "github.com.humbornjo.mizu.mizuoai_test.TestPatchedModel".
const _PATCHED_MODEL_NAME = "github.com.humbornjo.mizu.mizuoai_test.TestPatchedModel"

const _PATCH_LIB = `
openapi: 3.0.0
info: {title: lib, version: v1}
paths: {}
components:
  schemas:
    github.com.humbornjo.mizu.mizuoai_test.TestPatchedModel:
      type: object
      properties:
        name: {type: string}
        email: {type: string, pattern: "^[^@]+@[^@]+$"}
      required: [name, email]
`

const _PATCH_SHARED_OBJECT = `
openapi: 3.0.0
info: {title: a, version: v1}
paths: {}
components:
  schemas:
    example.com.test.Shared:
      type: object
      properties:
        name: {type: string}
`

const _PATCH_SHARED_STRING = `
openapi: 3.0.0
info: {title: b, version: v1}
paths: {}
components:
  schemas:
    example.com.test.Shared:
      type: string
`

func fetchDocument(t *testing.T, srv *mizu.Server) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	return recorder.Body.String()
}

// A patch schema carrying the reflected type's canonical name shadows the
// reflected schema at render: the CUE constraints win.
func TestMizuOai_WithDocumentPatchShadowsReflected(t *testing.T) {
	srv := mizu.NewServer("test")
	err := mizuoai.Initialize(srv, "test",
		mizuoai.WithDocumentPatch("example.com/test/lib", []byte(_PATCH_LIB)),
	)
	require.NoError(t, err)
	mizuoai.Get(srv, "/model", func(_ http.ResponseWriter, rx mizuoai.Rx[TestEmptyInput]) (TestPatchedModel, error) {
		return TestPatchedModel{}, nil
	})

	document := fetchDocument(t, srv)
	assert.Contains(t, document, "$ref: '#/components/schemas/"+_PATCHED_MODEL_NAME+"'")
	// The reflected schema has no pattern; only the patch does.
	assert.Contains(t, document, `^[^@]+@[^@]+$`)
}

// Two patches contributing the same schema with identical content dedupe
// silently.
func TestMizuOai_WithDocumentPatchDedupesIdentical(t *testing.T) {
	srv := mizu.NewServer("test")
	err := mizuoai.Initialize(srv, "test",
		mizuoai.WithDocumentPatch("example.com/test/a", []byte(_PATCH_SHARED_OBJECT)),
		mizuoai.WithDocumentPatch("example.com/test/b", []byte(_PATCH_SHARED_OBJECT)),
	)
	require.NoError(t, err)
	assert.Contains(t, fetchDocument(t, srv), "example.com.test.Shared")
}

// A name repeated across patches dedupes by name — canonical naming
// makes the name the schema's identity; the first patch wins, later ones
// are dropped silently.
func TestMizuOai_WithDocumentPatchFirstWins(t *testing.T) {
	srv := mizu.NewServer("test")
	err := mizuoai.Initialize(srv, "test",
		mizuoai.WithDocumentPatch("example.com/test/a", []byte(_PATCH_SHARED_OBJECT)),
		mizuoai.WithDocumentPatch("example.com/test/b", []byte(_PATCH_SHARED_STRING)),
	)
	require.NoError(t, err)
	document := fetchDocument(t, srv)
	assert.Contains(t, document, "example.com.test.Shared")
	assert.Contains(t, document, "type: object")
}

// An unparseable patch panics at option construction, naming the
// provenance.
func TestMizuOai_WithDocumentPatchParsePanics(t *testing.T) {
	assert.Panics(t, func() {
		mizuoai.WithDocumentPatch("example.com/test/bad", []byte("{{{"))
	})
}

// A patch without components is a no-op.
func TestMizuOai_WithDocumentPatchEmpty(t *testing.T) {
	srv := mizu.NewServer("test")
	err := mizuoai.Initialize(srv, "test",
		mizuoai.WithDocumentPatch("example.com/test/empty", []byte(`
openapi: 3.0.0
info: {title: empty, version: v1}
paths: {}
`)),
	)
	require.NoError(t, err)
	assert.NotContains(t, fetchDocument(t, srv), "example.com.test")
}

type TestReflectedItem struct {
	Id   string `json:"id"`
	Name string `json:"name"`
}

type TestOverriddenModel struct {
	Value string `json:"value"`
}

const (
	_REFLECTED_ITEM_NAME   = "github.com.humbornjo.mizu.mizuoai_test.TestReflectedItem"
	_OVERRIDDEN_MODEL_NAME = "github.com.humbornjo.mizu.mizuoai_test.TestOverriddenModel"

	_PATCH_RICH = `
openapi: 3.1.0
info: {title: rich, version: v1}
paths: {}
components:
  schemas:
    github.com.humbornjo.mizu.mizuoai_test.TestPatchedModel:
      type: object
      properties:
        name: {type: string}
        email: {type: string, pattern: "^[^@]+@[^@]+$"}
        pet:
          $ref: '#/components/schemas/example.com.api.Pet'
        child:
          $ref: '#/components/schemas/example.com.api.CycleA'
      required: [name, email]
    example.com.api.Pet:
      oneOf:
        - $ref: '#/components/schemas/example.com.api.Dog'
        - $ref: '#/components/schemas/example.com.api.Cat'
      discriminator:
        propertyName: kind
        mapping:
          dog: '#/components/schemas/example.com.api.Dog'
          cat: example.com.api.Cat
          bird: example.com.api.Bird
    example.com.api.Bird:
      type: object
      properties:
        wingspan: {type: integer}
    example.com.api.Dog:
      allOf:
        - $ref: '#/components/schemas/example.com.api.Tag'
        - type: object
          properties:
            bark: {type: boolean}
    example.com.api.Cat:
      anyOf:
        - type: object
          properties:
            meow: {type: boolean}
        - $ref: '#/components/schemas/example.com.api.Tag'
    example.com.api.Tag:
      type: object
      properties:
        label: {type: string}
    example.com.api.CycleA:
      type: object
      properties:
        next:
          $ref: '#/components/schemas/example.com.api.CycleB'
    example.com.api.CycleB:
      type: object
      properties:
        prev:
          $ref: '#/components/schemas/example.com.api.CycleA'
    example.com.api.WebhookPayload:
      type: object
      properties:
        event: {type: string}
    example.com.api.ErrorDetail:
      type: object
      properties:
        code: {type: string}
    example.com.api.ComponentRefHelper:
      type: object
      properties:
        note: {type: string}
    example.com.api.GetModelOperation:
      type: object
      properties:
        unused: {type: string}
    example.com.api.GetModelRequest:
      type: object
      properties:
        unused: {type: string}
    example.com.api.UnreachableHelper:
      type: object
      properties:
        loop:
          $ref: '#/components/schemas/example.com.api.UnreachableLoop'
    example.com.api.UnreachableLoop:
      type: object
      properties:
        back:
          $ref: '#/components/schemas/example.com.api.UnreachableHelper'
`

	_BASE_WITH_SCHEMA = `
openapi: 3.1.0
info: {title: base, version: v1}
paths: {}
components:
  schemas:
    BaseKeptSchema:
      type: object
      properties:
        id: {type: string}
`
)

func fetchDocumentAt(t *testing.T, srv *mizu.Server, target string) string {
	t.Helper()
	recorder := httptest.NewRecorder()
	srv.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	return recorder.Body.String()
}

func parseSchemaKeys(t *testing.T, raw string, isJSON bool) map[string]any {
	t.Helper()
	var doc map[string]any
	if isJSON {
		require.NoError(t, json.Unmarshal([]byte(raw), &doc))
	} else {
		require.NoError(t, yaml.Unmarshal([]byte(raw), &doc))
	}
	components, ok := doc["components"].(map[string]any)
	if !ok {
		return map[string]any{}
	}
	schemas, ok := components["schemas"].(map[string]any)
	if !ok {
		return map[string]any{}
	}
	return schemas
}

func TestMizuOai_WithDocumentPrunePatchedSchemas(t *testing.T) {
	explicitComponents := func() *v3.Components {
		return &v3.Components{
			Schemas: orderedmap.ToOrderedMap(map[string]*base.SchemaProxy{
				"ExplicitComponentSchema": base.CreateSchemaProxy(&base.Schema{
					Type: []string{"object"},
					Properties: orderedmap.ToOrderedMap(map[string]*base.SchemaProxy{
						"helper": base.CreateSchemaProxyRef("#/components/schemas/example.com.api.ComponentRefHelper"),
					}),
				}),
			}),
			Responses: orderedmap.ToOrderedMap(map[string]*v3.Response{
				"ProblemResponse": {
					Description: "problem",
					Content: orderedmap.ToOrderedMap(map[string]*v3.MediaType{
						"application/json": {
							Schema: base.CreateSchemaProxyRef("#/components/schemas/example.com.api.ErrorDetail"),
						},
					}),
				},
			}),
		}
	}

	webhookItem := func() *v3.PathItem {
		return &v3.PathItem{
			Post: &v3.Operation{
				RequestBody: &v3.RequestBody{
					Content: orderedmap.ToOrderedMap(map[string]*v3.MediaType{
						"application/json": {
							Schema: base.CreateSchemaProxyRef("#/components/schemas/example.com.api.WebhookPayload"),
						},
					}),
				},
				Responses: &v3.Responses{
					Codes: orderedmap.ToOrderedMap(map[string]*v3.Response{
						"200": {Description: "ok"},
					}),
				},
			},
		}
	}

	cases := []struct {
		name     string
		prune    bool
		asJSON   bool
		wantKeep []string
		wantDrop []string
	}{
		{
			name:   "default preserves unreachable patched schemas",
			prune:  false,
			asJSON: false,
			wantKeep: []string{
				_PATCHED_MODEL_NAME,
				_REFLECTED_ITEM_NAME,
				"BaseKeptSchema",
				"ExplicitComponentSchema",
				"example.com.api.Pet",
				"example.com.api.Dog",
				"example.com.api.Cat",
				"example.com.api.Bird",
				"example.com.api.Tag",
				"example.com.api.CycleA",
				"example.com.api.CycleB",
				"example.com.api.WebhookPayload",
				"example.com.api.ErrorDetail",
				"example.com.api.ComponentRefHelper",
				"example.com.api.GetModelOperation",
				"example.com.api.GetModelRequest",
				"example.com.api.UnreachableHelper",
				"example.com.api.UnreachableLoop",
			},
		},
		{
			name:   "prune YAML drops unreachable patched schemas and keeps reachable transitive and explicit",
			prune:  true,
			asJSON: false,
			wantKeep: []string{
				_PATCHED_MODEL_NAME,
				_REFLECTED_ITEM_NAME,
				"BaseKeptSchema",
				"ExplicitComponentSchema",
				"example.com.api.Pet",
				"example.com.api.Dog",
				"example.com.api.Cat",
				"example.com.api.Bird",
				"example.com.api.Tag",
				"example.com.api.CycleA",
				"example.com.api.CycleB",
				"example.com.api.WebhookPayload",
				"example.com.api.ErrorDetail",
				"example.com.api.ComponentRefHelper",
			},
			wantDrop: []string{
				"example.com.api.GetModelOperation",
				"example.com.api.GetModelRequest",
				"example.com.api.UnreachableHelper",
				"example.com.api.UnreachableLoop",
			},
		},
		{
			name:   "prune JSON drops unreachable patched schemas and validates",
			prune:  true,
			asJSON: true,
			wantKeep: []string{
				_PATCHED_MODEL_NAME,
				_REFLECTED_ITEM_NAME,
				"BaseKeptSchema",
				"ExplicitComponentSchema",
				"example.com.api.Pet",
				"example.com.api.Dog",
				"example.com.api.Cat",
				"example.com.api.Bird",
				"example.com.api.Tag",
				"example.com.api.CycleA",
				"example.com.api.CycleB",
				"example.com.api.WebhookPayload",
				"example.com.api.ErrorDetail",
				"example.com.api.ComponentRefHelper",
			},
			wantDrop: []string{
				"example.com.api.GetModelOperation",
				"example.com.api.GetModelRequest",
				"example.com.api.UnreachableHelper",
				"example.com.api.UnreachableLoop",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := mizu.NewServer("test")
			opts := []mizuoai.DocumentOption{
				mizuoai.WithDocumentBase([]byte(_BASE_WITH_SCHEMA)),
				mizuoai.WithDocumentPatch("example.com/api", []byte(_PATCH_RICH)),
				mizuoai.WithDocumentComponents(explicitComponents()),
				mizuoai.WithDocumentWebhook("onEvent", webhookItem()),
			}
			if tc.prune {
				opts = append(opts, mizuoai.WithDocumentPrunePatchedSchemas())
			}
			if tc.asJSON {
				opts = append(opts, mizuoai.WithDocumentJSON())
			}

			require.NoError(t, mizuoai.Initialize(srv, "test", opts...))
			mizuoai.Get(srv, "/model", func(_ http.ResponseWriter, rx mizuoai.Rx[TestEmptyInput]) (TestPatchedModel, error) {
				return TestPatchedModel{}, nil
			})
			mizuoai.Get(srv, "/item", func(_ http.ResponseWriter, rx mizuoai.Rx[TestEmptyInput]) (TestReflectedItem, error) {
				return TestReflectedItem{}, nil
			})

			target := "/openapi.yaml"
			if tc.asJSON {
				target = "/openapi.json"
			}
			first := fetchDocumentAt(t, srv, target)
			second := fetchDocumentAt(t, srv, target)
			assert.Equal(t, first, second)

			schemas := parseSchemaKeys(t, first, tc.asJSON)
			for _, key := range tc.wantKeep {
				assert.Contains(t, schemas, key)
			}
			for _, key := range tc.wantDrop {
				assert.NotContains(t, schemas, key)
			}
		})
	}
}

func TestMizuOai_WithDocumentPatchAndComponentsOrder(t *testing.T) {
	makeComponents := func() *v3.Components {
		return &v3.Components{
			Schemas: orderedmap.ToOrderedMap(map[string]*base.SchemaProxy{
				"example.com.test.Shared": base.CreateSchemaProxy(&base.Schema{
					Type:        []string{"string"},
					Description: "from components",
				}),
				"ExplicitOnly": base.CreateSchemaProxy(&base.Schema{
					Type: []string{"boolean"},
				}),
			}),
		}
	}

	extraPatch := `
openapi: 3.1.0
info: {title: extra, version: v1}
paths: {}
components:
  schemas:
    example.com.test.Shared:
      type: object
      description: from patch
    example.com.test.UnreferencedPatch:
      type: integer
`

	cases := []struct {
		name string
		opts []mizuoai.DocumentOption
	}{
		{
			name: "patch before components",
			opts: []mizuoai.DocumentOption{
				mizuoai.WithDocumentPatch("example.com/test", []byte(extraPatch)),
				mizuoai.WithDocumentComponents(makeComponents()),
				mizuoai.WithDocumentPrunePatchedSchemas(),
			},
		},
		{
			name: "components before patch",
			opts: []mizuoai.DocumentOption{
				mizuoai.WithDocumentComponents(makeComponents()),
				mizuoai.WithDocumentPatch("example.com/test", []byte(extraPatch)),
				mizuoai.WithDocumentPrunePatchedSchemas(),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := mizu.NewServer("test")
			require.NoError(t, mizuoai.Initialize(srv, "test", tc.opts...))

			raw := fetchDocument(t, srv)
			schemas := parseSchemaKeys(t, raw, false)

			assert.Contains(t, schemas, "ExplicitOnly")
			assert.Contains(t, schemas, "example.com.test.Shared")
			assert.NotContains(t, schemas, "example.com.test.UnreferencedPatch")

			shared, ok := schemas["example.com.test.Shared"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "string", shared["type"])
			assert.Equal(t, "from components", shared["description"])
		})
	}
}

func TestMizuOai_WithDocumentSchemaNameFunc(t *testing.T) {
	trimPrefix := func(canonical string) string {
		for _, prefix := range []string{
			"github.com.humbornjo.mizu.mizuoai_test.",
			"example.com.api.",
			"example.com.other.",
		} {
			if short, ok := strings.CutPrefix(canonical, prefix); ok {
				return short
			}
		}
		return canonical
	}

	// Patch includes a colliding unreachable schema (example.com.other.Tag -> Api_Tag)
	// that would collide with example.com.api.Tag unless pruning runs before renaming.
	patchWithPrunableCollision := _PATCH_RICH + `
    example.com.other.Tag:
      type: string
`

	for _, asJSON := range []bool{false, true} {
		name := "YAML"
		if asJSON {
			name = "JSON"
		}
		t.Run(name, func(t *testing.T) {
			srv := mizu.NewServer("test")
			opts := []mizuoai.DocumentOption{
				mizuoai.WithDocumentPatch("example.com/api", []byte(patchWithPrunableCollision)),
				mizuoai.WithDocumentComponents(&v3.Components{
					Responses: orderedmap.ToOrderedMap(map[string]*v3.Response{
						"ProblemResponse": {
							Description: "problem",
							Content: orderedmap.ToOrderedMap(map[string]*v3.MediaType{
								"application/json": {
									Schema: base.CreateSchemaProxyRef("#/components/schemas/example.com.api.ErrorDetail"),
								},
							}),
						},
					}),
				}),
				mizuoai.WithDocumentSchemaName[TestOverriddenModel]("ExplicitOverride"),
				mizuoai.WithDocumentPrunePatchedSchemas(),
				mizuoai.WithDocumentSchemaNameFunc(func(canonical string) string {
					return "Api_" + trimPrefix(canonical)
				}),
			}
			if asJSON {
				opts = append(opts, mizuoai.WithDocumentJSON())
			}

			require.NoError(t, mizuoai.Initialize(srv, "test", opts...))
			mizuoai.Get(srv, "/model", func(_ http.ResponseWriter, rx mizuoai.Rx[TestEmptyInput]) (TestPatchedModel, error) {
				return TestPatchedModel{}, nil
			})
			mizuoai.Get(srv, "/item", func(_ http.ResponseWriter, rx mizuoai.Rx[TestEmptyInput]) (TestReflectedItem, error) {
				return TestReflectedItem{}, nil
			})
			mizuoai.Get(srv, "/override", func(_ http.ResponseWriter, rx mizuoai.Rx[TestEmptyInput]) (TestOverriddenModel, error) {
				return TestOverriddenModel{}, nil
			})

			target := "/openapi.yaml"
			if asJSON {
				target = "/openapi.json"
			}
			raw := fetchDocumentAt(t, srv, target)
			schemas := parseSchemaKeys(t, raw, asJSON)

			// Surviving schemas are renamed; explicit override is untouched; pruned schemas are gone.
			assert.Contains(t, schemas, "Api_TestPatchedModel")
			assert.Contains(t, schemas, "Api_TestReflectedItem")
			assert.Contains(t, schemas, "Api_Pet")
			assert.Contains(t, schemas, "Api_Dog")
			assert.Contains(t, schemas, "Api_Cat")
			assert.Contains(t, schemas, "Api_Bird")
			assert.Contains(t, schemas, "Api_Tag")
			assert.Contains(t, schemas, "Api_CycleA")
			assert.Contains(t, schemas, "Api_CycleB")
			assert.Contains(t, schemas, "Api_ErrorDetail")
			assert.Contains(t, schemas, "ExplicitOverride")
			assert.NotContains(t, schemas, "Api_ExplicitOverride")
			assert.NotContains(t, schemas, _PATCHED_MODEL_NAME)
			assert.NotContains(t, schemas, _REFLECTED_ITEM_NAME)
			assert.NotContains(t, schemas, "example.com.api.Pet")
			assert.NotContains(t, schemas, "example.com.other.Tag")

			// Verify $refs across paths, nested properties, allOf/oneOf/anyOf, discriminator.mapping, and components.
			assert.Contains(t, raw, "#/components/schemas/Api_TestPatchedModel")
			assert.Contains(t, raw, "#/components/schemas/Api_TestReflectedItem")
			assert.Contains(t, raw, "#/components/schemas/ExplicitOverride")
			assert.Contains(t, raw, "#/components/schemas/Api_Pet")
			assert.Contains(t, raw, "#/components/schemas/Api_Dog")
			assert.Contains(t, raw, "#/components/schemas/Api_Cat")
			assert.Contains(t, raw, "#/components/schemas/Api_Tag")
			assert.Contains(t, raw, "#/components/schemas/Api_CycleA")
			assert.Contains(t, raw, "#/components/schemas/Api_CycleB")
			assert.Contains(t, raw, "#/components/schemas/Api_ErrorDetail")
			assert.NotContains(t, raw, "#/components/schemas/example.com.api.")
			assert.NotContains(t, raw, "#/components/schemas/github.com.")

			// Verify bare schema name in discriminator.mapping was rewritten too.
			pet, ok := schemas["Api_Pet"].(map[string]any)
			require.True(t, ok)
			disc, ok := pet["discriminator"].(map[string]any)
			require.True(t, ok)
			mapping, ok := disc["mapping"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "#/components/schemas/Api_Dog", mapping["dog"])
			assert.Equal(t, "Api_Cat", mapping["cat"])
			assert.Equal(t, "Api_Bird", mapping["bird"])
		})
	}
}

func TestMizuOai_WithDocumentSchemaNameFuncErrors(t *testing.T) {
	twoSchemasPatch := `
openapi: 3.1.0
info: {title: collide, version: v1}
paths: {}
components:
  schemas:
    example.com.a.Item:
      type: object
      properties:
        a: {type: string}
    example.com.b.Item:
      type: object
      properties:
        b: {type: string}
`

	cases := []struct {
		name    string
		opts    []mizuoai.DocumentOption
		wantErr string
	}{
		{
			name: "empty name",
			opts: []mizuoai.DocumentOption{
				mizuoai.WithDocumentPatch("example.com/a", []byte(_PATCH_SHARED_OBJECT)),
				mizuoai.WithDocumentSchemaNameFunc(func(string) string { return "" }),
			},
			wantErr: "empty name",
		},
		{
			name: "invalid characters slash",
			opts: []mizuoai.DocumentOption{
				mizuoai.WithDocumentPatch("example.com/a", []byte(_PATCH_SHARED_OBJECT)),
				mizuoai.WithDocumentSchemaNameFunc(func(string) string { return "bad/name" }),
			},
			wantErr: "invalid",
		},
		{
			name: "invalid characters space",
			opts: []mizuoai.DocumentOption{
				mizuoai.WithDocumentPatch("example.com/a", []byte(_PATCH_SHARED_OBJECT)),
				mizuoai.WithDocumentSchemaNameFunc(func(string) string { return "bad name" }),
			},
			wantErr: "invalid",
		},
		{
			name: "name collision between two schemas",
			opts: []mizuoai.DocumentOption{
				mizuoai.WithDocumentPatch("example.com/collide", []byte(twoSchemasPatch)),
				mizuoai.WithDocumentSchemaNameFunc(func(s string) string {
					parts := strings.Split(s, ".")
					return parts[len(parts)-1]
				}),
			},
			wantErr: "collision",
		},
		{
			name: "collision with explicit WithDocumentSchemaName override",
			opts: []mizuoai.DocumentOption{
				mizuoai.WithDocumentComponents(&v3.Components{
					Schemas: orderedmap.ToOrderedMap(map[string]*base.SchemaProxy{
						"ExplicitOverride": base.CreateSchemaProxy(&base.Schema{Type: []string{"string"}}),
					}),
				}),
				mizuoai.WithDocumentPatch("example.com/a", []byte(_PATCH_SHARED_OBJECT)),
				mizuoai.WithDocumentSchemaName[TestOverriddenModel]("ExplicitOverride"),
				mizuoai.WithDocumentSchemaNameFunc(func(string) string { return "ExplicitOverride" }),
			},
			wantErr: "collision",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := mizu.NewServer("test")
			err := mizuoai.Initialize(srv, "test", tc.opts...)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}
