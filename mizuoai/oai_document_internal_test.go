package mizuoai

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pb33f/libopenapi/datamodel/high/base"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
	"github.com/pb33f/libopenapi/orderedmap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/humbornjo/mizu/mizuoai/internal"
)

func TestMizuOai_DocumentConfigRenderIdempotent(t *testing.T) {
	patch := `
openapi: 3.1.0
info: {title: patch, version: v1}
paths: {}
components:
  schemas:
    example.com.pkg.Used:
      type: object
      properties:
        name: {type: string}
    example.com.pkg.Unused:
      type: object
      properties:
        extra: {type: string}
`

	cfg := &documentConfig{
		operationIds:    make(map[string]string),
		operationRoutes: make(map[string]bool),
		overridedNames:  make(map[string]string),
		patchedSchemas:  make(map[string]string),
		renderFormat:    _RENDER_FORMAT_YAML,
		base: &v3.Document{
			Paths:      &v3.Paths{PathItems: orderedmap.New[string, *v3.PathItem]()},
			Components: internal.NewComponents(),
			Webhooks:   orderedmap.New[string, *v3.PathItem](),
		},
		override: &v3.Document{
			Version:    _OPENAPI_VERSION,
			Info:       &base.Info{Title: "test"},
			Components: internal.NewComponents(),
		},
	}

	for _, opt := range []DocumentOption{
		WithDocumentPatch("example.com/pkg", []byte(patch)),
		WithDocumentComponents(&v3.Components{
			Schemas: orderedmap.ToOrderedMap(map[string]*base.SchemaProxy{
				"ExplicitSchema": base.CreateSchemaProxy(&base.Schema{Type: []string{"string"}}),
			}),
		}),
		WithDocumentPrunePatchedSchemas(),
		WithDocumentSchemaNameFunc(func(canonical string) string {
			return strings.TrimPrefix(canonical, "example.com.pkg.")
		}),
	} {
		opt(cfg)
	}

	// Render before any route is registered (as Initialize does): all patched schemas are pruned
	// from this render, yet cfg.override.Components must remain untouched for later renders.
	beforeRoutes, err := cfg.Render(_RENDER_FORMAT_YAML)
	require.NoError(t, err)
	assert.NotContains(t, string(beforeRoutes), "Used")
	assert.Contains(t, string(beforeRoutes), "ExplicitSchema")

	// Register an operation referencing example.com.pkg.Used.
	require.NoError(t, cfg.RegisterOperation(&operationConfig{
		method: http.MethodGet,
		path:   "/used",
		override: &v3.Operation{
			Responses: &v3.Responses{
				Codes: orderedmap.ToOrderedMap(map[string]*v3.Response{
					"200": {
						Description: "ok",
						Content: orderedmap.ToOrderedMap(map[string]*v3.MediaType{
							"application/json": {
								Schema: base.CreateSchemaProxyRef("#/components/schemas/example.com.pkg.Used"),
							},
						}),
					},
				}),
			},
		},
	}))

	yamlFirst, err := cfg.Render(_RENDER_FORMAT_YAML)
	require.NoError(t, err)
	jsonRender, err := cfg.Render(_RENDER_FORMAT_JSON)
	require.NoError(t, err)
	yamlSecond, err := cfg.Render(_RENDER_FORMAT_YAML)
	require.NoError(t, err)

	assert.Equal(t, string(yamlFirst), string(yamlSecond))
	assert.Contains(t, string(yamlFirst), "#/components/schemas/Used")
	assert.NotContains(t, string(yamlFirst), "Unused")
	assert.Contains(t, string(jsonRender), `"#/components/schemas/Used"`)
	assert.NotContains(t, string(jsonRender), "Unused")

	// Verify base.Components and override.Components were not mutated in place.
	assert.Nil(t, cfg.base.Components.Schemas)
	require.NotNil(t, cfg.override.Components.Schemas)
	assert.Equal(t, 3, cfg.override.Components.Schemas.Len())
	_, hasUsed := cfg.override.Components.Schemas.Get("example.com.pkg.Used")
	_, hasUnused := cfg.override.Components.Schemas.Get("example.com.pkg.Unused")
	_, hasExplicit := cfg.override.Components.Schemas.Get("ExplicitSchema")
	assert.True(t, hasUsed)
	assert.True(t, hasUnused)
	assert.True(t, hasExplicit)
}
