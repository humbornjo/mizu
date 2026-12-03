package mizucue_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"cuelang.org/go/cue"
	"cuelang.org/go/encoding/openapi"

	"github.com/humbornjo/mizu/mizucue"
)

const _TEST_MODULE_CUE = "module: \"example.com/test\"\nlanguage: version: \"v0.16.1\"\n"

// loadTestModule loads the fixture CUE module under internal/testdata:
// package app holds constrained, cross-package-referencing definitions;
// package lib holds the shared #Named and #Status definitions.
func loadTestModule(t *testing.T) mizucue.Module {
	t.Helper()
	module, err := mizucue.LoadModule(os.DirFS("internal/testdata"))
	if err != nil {
		t.Fatal(err)
	}
	return module
}

func TestModule_Extract(t *testing.T) {
	module := loadTestModule(t)
	schema, err := module.Extract("app")
	if err != nil {
		t.Fatal(err)
	}
	address := TestAddress{Street: "1 Infinite Loop", City: "Cupertino", ZipCode: "95014"}
	if err := schema.Validate(address); err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(TestAddress{}); err == nil {
		t.Fatal("Validate() succeeded for an empty address")
	}
	lib, err := module.Extract("lib")
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.Validate(TestNamed{Name: "ok"}); err != nil {
		t.Fatal(err)
	}
	if _, err := module.Extract("missing"); err == nil ||
		!strings.Contains(err.Error(), "extract CUE package missing: package not found") {
		t.Fatalf("Extract() error = %v", err)
	}
	defer func() {
		if recovered := recover(); recovered == nil {
			t.Fatal("MustExtract() did not panic")
		}
	}()
	module.MustExtract("missing")
}

func TestModule_OpenAPIs(t *testing.T) {
	documents, err := loadTestModule(t).OpenAPIs(nil)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	byPath := map[string]map[string]any{}
	for path, data := range documents {
		order = append(order, path)
		var document map[string]any
		if err := json.Unmarshal(data, &document); err != nil {
			t.Fatalf("package %s: invalid JSON: %v", path, err)
		}
		byPath[path] = document
	}
	if len(order) != 2 ||
		order[0] != "example.com/mizucue/test/app" ||
		order[1] != "example.com/mizucue/test/lib" {
		t.Fatalf("iteration order = %v", order)
	}
	app := byPath["example.com/mizucue/test/app"]
	schemas := app["components"].(map[string]any)["schemas"].(map[string]any)
	if _, ok := schemas["example.com.mizucue.test.app.TestModel"]; !ok {
		t.Fatalf("app schemas = %#v", schemas)
	}
	raw, _ := json.Marshal(app)
	if !strings.Contains(string(raw), `"$ref":"#/components/schemas/example.com.mizucue.test.lib.TestNamed"`) {
		t.Fatalf("app cross-package reference = %s", raw)
	}
	lib := byPath["example.com/mizucue/test/lib"]
	libSchemas := lib["components"].(map[string]any)["schemas"].(map[string]any)
	if _, ok := libSchemas["example.com.mizucue.test.lib.TestNamed"]; !ok {
		t.Fatalf("lib schemas = %#v", libSchemas)
	}
}

func TestModule_OpenAPIsNameFuncOverride(t *testing.T) {
	documents, err := loadTestModule(t).OpenAPIs(&openapi.Config{
		NameFunc: func(_ cue.Value, path cue.Path) string {
			return "custom." + path.String()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range documents {
		var document map[string]any
		if err := json.Unmarshal(data, &document); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(document)
		if strings.Contains(string(raw), "example.com.mizucue.test") {
			t.Fatalf("default naming leaked through override: %s", raw)
		}
	}
}

// Two packages defining the same definition name must coexist in the
// consuming package's document — the CUE generator's bare naming
// silently overwrites one of them.
func TestModule_OpenAPIsSameNameCoexist(t *testing.T) {
	module, err := mizucue.LoadModule(fstest.MapFS{
		"cue.mod/module.cue": {Data: []byte(_TEST_MODULE_CUE)},
		"a/schema.cue":       {Data: []byte("package a\n#Config: {a: string}")},
		"b/schema.cue": {Data: []byte(`package b
import "example.com/test/a"
#Config: {b: string, ref: a.#Config}
`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range module.MustOpenAPIs(nil) {
		if path != "example.com/test/b" {
			continue
		}
		var document map[string]any
		if err := json.Unmarshal(data, &document); err != nil {
			t.Fatal(err)
		}
		schemas := document["components"].(map[string]any)["schemas"].(map[string]any)
		if _, ok := schemas["example.com.test.a.Config"]; !ok {
			t.Fatalf("imported Config missing: %#v", schemas)
		}
		if _, ok := schemas["example.com.test.b.Config"]; !ok {
			t.Fatalf("own Config missing: %#v", schemas)
		}
		raw, _ := json.Marshal(document)
		if !strings.Contains(string(raw), `"$ref":"#/components/schemas/example.com.test.a.Config"`) {
			t.Fatalf("cross-package reference = %s", raw)
		}
	}
}

func TestModule_OpenAPIsConfigPassthrough(t *testing.T) {
	info := map[string]any{"title": "T", "version": "v1"}
	documents, err := loadTestModule(t).OpenAPIs(&openapi.Config{Info: info})
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range documents {
		var document map[string]any
		if err := json.Unmarshal(data, &document); err != nil {
			t.Fatal(err)
		}
		got := document["info"].(map[string]any)
		if got["title"] != "T" || got["version"] != "v1" || len(got) != 2 {
			t.Fatalf("info = %#v", got)
		}
	}
	if len(info) != 2 {
		t.Fatalf("caller info mutated: %#v", info)
	}
}

func TestModule_Instances(t *testing.T) {
	module := loadTestModule(t)
	var got []string
	for instance := range module.Instances() {
		importPath, _, _ := strings.Cut(instance.ImportPath, "@")
		got = append(got, importPath+":"+instance.PkgName)
	}
	want := []string{
		"example.com/mizucue/test/app:app",
		"example.com/mizucue/test/lib:lib",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Instances() = %v", got)
	}
}

func TestModule_OpenAPIsPackageFailure(t *testing.T) {
	module, err := mizucue.LoadModule(fstest.MapFS{
		"cue.mod/module.cue": {Data: []byte(_TEST_MODULE_CUE)},
		"bad/schema.cue":     {Data: []byte(`package bad` + "\n" + `#Bad: string & != "x"`)},
		"good/schema.cue":    {Data: []byte("package good\n#Good: {name: string}")},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = module.OpenAPIs(nil)
	if err == nil || !strings.Contains(err.Error(), "generate OpenAPI for CUE package example.com/test/bad") {
		t.Fatalf("OpenAPIs() error = %v", err)
	}
	defer func() {
		if recovered := recover(); recovered == nil ||
			!strings.Contains(fmt.Sprint(recovered), "generate OpenAPI for CUE package example.com/test/bad") {
			t.Fatalf("MustOpenAPIs() panic = %v", recovered)
		}
	}()
	module.MustOpenAPIs(nil)
}

func TestMizucue_LoadModuleRejectsSymlink(t *testing.T) {
	outsideDir := t.TempDir()
	outsidePath := filepath.Join(outsideDir, "external.cue")
	if err := os.WriteFile(outsidePath, []byte("package app\n#OutsideMarker: {secret: string}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	moduleDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(moduleDir, "cue.mod"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "cue.mod", "module.cue"), []byte(_TEST_MODULE_CUE), 0o600); err != nil {
		t.Fatal(err)
	}
	appDir := filepath.Join(moduleDir, "app")
	if err := os.MkdirAll(appDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "schema.cue"), []byte("package app\n#Local: {name: string}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	relTarget, err := filepath.Rel(appDir, outsidePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relTarget, filepath.Join(appDir, "external.cue")); err != nil {
		t.Fatal(err)
	}

	mod, err := mizucue.LoadModule(os.DirFS(moduleDir))
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("LoadModule() = (%v, %v), want symlink error", mod, err)
	}
}

func TestMizucue_LoadModuleRejectsFIFO(t *testing.T) {
	moduleDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(moduleDir, "cue.mod"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(moduleDir, "cue.mod", "module.cue"), []byte(_TEST_MODULE_CUE), 0o600); err != nil {
		t.Fatal(err)
	}
	appDir := filepath.Join(moduleDir, "app")
	if err := os.MkdirAll(appDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "schema.cue"), []byte("package app\n#Local: {name: string}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(appDir, "pipe.cue")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}

	type result struct {
		mod mizucue.Module
		err error
	}
	done := make(chan result, 1)
	go func() {
		mod, err := mizucue.LoadModule(os.DirFS(moduleDir))
		done <- result{mod: mod, err: err}
	}()

	select {
	case res := <-done:
		if res.err == nil || !strings.Contains(res.err.Error(), "non-regular file") {
			t.Fatalf("LoadModule() = (%v, %v), want non-regular file error", res.mod, res.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("LoadModule() blocked on FIFO")
	}
}

func TestMizucue_OpenAPIsExcludeAttribute(t *testing.T) {
	tests := []struct {
		name        string
		files       fstest.MapFS
		pkgPath     string
		wantSchemas []string
		omitSchemas []string
		check       func(t *testing.T, schemas map[string]any)
	}{
		{
			name: "unreferenced operation omitted",
			files: fstest.MapFS{
				"cue.mod/module.cue": {Data: []byte(_TEST_MODULE_CUE)},
				"app/schema.cue": {Data: []byte(`package app

#FooOperation: {
	summary:     "List items"
	operationId: "listItems"
	responses: "200": description: "ok"
	unsupported: string & != "x"
} @openapi(-)

#Keep: {
	name: string
}
`)},
			},
			pkgPath:     "example.com/test/app",
			wantSchemas: []string{"example.com.test.app.Keep"},
			omitSchemas: []string{"example.com.test.app.FooOperation"},
		},
		{
			name: "referenced helper omitted and inlined",
			files: fstest.MapFS{
				"cue.mod/module.cue": {Data: []byte(_TEST_MODULE_CUE)},
				"app/schema.cue": {Data: []byte(`package app

#Helper: {
	code:  string
	label: string
} @openapi(-)

#Item: {
	id:   string
	meta: #Helper
}
`)},
			},
			pkgPath:     "example.com/test/app",
			wantSchemas: []string{"example.com.test.app.Item"},
			omitSchemas: []string{"example.com.test.app.Helper"},
			check: func(t *testing.T, schemas map[string]any) {
				t.Helper()
				item := schemas["example.com.test.app.Item"].(map[string]any)
				props := item["properties"].(map[string]any)
				meta := props["meta"].(map[string]any)
				if _, hasRef := meta["$ref"]; hasRef {
					t.Fatalf("meta should be inlined, got %#v", meta)
				}
				metaProps, ok := meta["properties"].(map[string]any)
				if !ok {
					t.Fatalf("meta properties missing: %#v", meta)
				}
				if _, ok := metaProps["code"]; !ok {
					t.Fatalf("meta.code missing: %#v", metaProps)
				}
				if _, ok := metaProps["label"]; !ok {
					t.Fatalf("meta.label missing: %#v", metaProps)
				}
			},
		},
		{
			name: "declaration and multiple openapi attributes omitted",
			files: fstest.MapFS{
				"cue.mod/module.cue": {Data: []byte(_TEST_MODULE_CUE)},
				"app/schema.cue": {Data: []byte(`package app

#DeclOmitted: {
	@openapi(-)
	hidden: string
}

#MultiAttrOmitted: {
	secret: string
} @openapi(custom) @openapi( - )

#Keep: {
	id: string
}
`)},
			},
			pkgPath: "example.com/test/app",
			wantSchemas: []string{
				"example.com.test.app.Keep",
			},
			omitSchemas: []string{
				"example.com.test.app.DeclOmitted",
				"example.com.test.app.MultiAttrOmitted",
			},
		},
		{
			name: "normal and non-excluding attributes emitted",
			files: fstest.MapFS{
				"cue.mod/module.cue": {Data: []byte(_TEST_MODULE_CUE)},
				"app/schema.cue": {Data: []byte(`package app

#Plain: {
	name: string
}

#OtherOpenAPIAttr: {
	title: string
} @openapi(custom)

#OtherAttr: {
	flag: bool
} @other(-)
`)},
			},
			pkgPath: "example.com/test/app",
			wantSchemas: []string{
				"example.com.test.app.Plain",
				"example.com.test.app.OtherOpenAPIAttr",
				"example.com.test.app.OtherAttr",
			},
		},
		{
			name: "cross-package referenced helper omitted and inlined",
			files: fstest.MapFS{
				"cue.mod/module.cue": {Data: []byte(_TEST_MODULE_CUE)},
				"lib/schema.cue": {Data: []byte(`package lib

#Helper: {
	code: string
} @openapi(-)
`)},
				"app/schema.cue": {Data: []byte(`package app

import "example.com/test/lib"

#Item: {
	meta: lib.#Helper
}
`)},
			},
			pkgPath:     "example.com/test/app",
			wantSchemas: []string{"example.com.test.app.Item"},
			omitSchemas: []string{"example.com.test.lib.Helper"},
			check: func(t *testing.T, schemas map[string]any) {
				t.Helper()
				item := schemas["example.com.test.app.Item"].(map[string]any)
				meta := item["properties"].(map[string]any)["meta"].(map[string]any)
				if _, hasRef := meta["$ref"]; hasRef {
					t.Fatalf("cross-package meta should be inlined, got %#v", meta)
				}
				metaProps, ok := meta["properties"].(map[string]any)
				if !ok {
					t.Fatalf("cross-package meta properties missing: %#v", meta)
				}
				if _, ok := metaProps["code"]; !ok {
					t.Fatalf("cross-package meta.code missing: %#v", metaProps)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mod, err := mizucue.LoadModule(tc.files)
			if err != nil {
				t.Fatal(err)
			}
			docs, err := mod.OpenAPIs(nil)
			if err != nil {
				t.Fatal(err)
			}
			var schemas map[string]any
			for path, data := range docs {
				if path != tc.pkgPath {
					continue
				}
				var doc map[string]any
				if err := json.Unmarshal(data, &doc); err != nil {
					t.Fatalf("package %s: invalid JSON: %v", path, err)
				}
				if components, ok := doc["components"].(map[string]any); ok {
					if got, ok := components["schemas"].(map[string]any); ok {
						schemas = got
					}
				}
			}
			if schemas == nil {
				t.Fatalf("package %s schemas not found", tc.pkgPath)
			}
			for _, want := range tc.wantSchemas {
				if _, ok := schemas[want]; !ok {
					t.Errorf("missing expected schema %q; got keys %#v", want, schemas)
				}
			}
			for _, omit := range tc.omitSchemas {
				if _, ok := schemas[omit]; ok {
					t.Errorf("unexpected omitted schema %q present in %#v", omit, schemas)
				}
			}
			if tc.check != nil {
				tc.check(t, schemas)
			}
		})
	}
}
