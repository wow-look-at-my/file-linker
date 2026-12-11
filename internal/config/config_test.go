package config

import _ "embed"

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const schemaPath = "../../config.schema.json"

func readSchema(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(schemaPath)
	require.NoError(t, err)
	return b
}

func testLoader(t *testing.T) *Loader {
	t.Helper()
	l, err := NewLoader(readSchema(t))
	require.NoError(t, err)
	return l
}

func Parse(b []byte) (*Config, error) {
	l, err := NewLoader(mustReadSchema())
	if err != nil {
		return nil, err
	}
	return l.Parse(b)
}

func mustReadSchema() []byte {
	b, err := os.ReadFile(schemaPath)
	if err != nil {
		panic(err)
	}
	return b
}

// schemaDoc is the part of the schema that the tests walk.
type schemaDoc struct {
	Required   []string                   `json:"required"`
	Properties map[string]json.RawMessage `json:"properties"`
	Defs       struct {
		Group struct {
			Required   []string                   `json:"required"`
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"group"`
	} `json:"$defs"`
}

func defaultsOf(t *testing.T, props map[string]json.RawMessage) map[string]any {
	t.Helper()
	out := map[string]any{}
	for name, raw := range props {
		var p struct {
			Default any `json:"default"`
		}
		require.NoError(t, json.Unmarshal(raw, &p))
		if p.Default != nil {
			out[name] = p.Default
		}
	}
	return out
}

// asMap turns v into the generic JSON form, so it compares with values read from the schema.
func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(b, &m))
	return m
}

// normalize passes one schema value through the Go type of the key, so "1h" compares equal to "1h0m0s".
func normalize(t *testing.T, target any, name string, v any) any {
	t.Helper()
	b, err := json.Marshal(map[string]any{name: v})
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(b, target))
	return asMap(t, target)[name]
}

func TestDefaultsMatchSchema(t *testing.T) {
	var doc schemaDoc
	require.NoError(t, json.Unmarshal(readSchema(t), &doc))
	top := defaultsOf(t, doc.Properties)
	group := defaultsOf(t, doc.Defs.Group.Properties)
	require.NotEmpty(t, top)
	require.NotEmpty(t, group)

	cfg, err := testLoader(t).Parse([]byte(`{"groups":[{"paths":["/data"]}]}`))
	require.NoError(t, err)
	got := asMap(t, cfg)
	for name, want := range top {
		assert.Equal(t, normalize(t, &Config{}, name, want), got[name], "top-level %q", name)
	}
	gotGroup := asMap(t, cfg.Groups[0])
	for name, want := range group {
		if name == "name" {
			continue
		}
		assert.Equal(t, normalize(t, &Group{}, name, want), gotGroup[name], "group %q", name)
	}
	assert.Equal(t, "group0", cfg.Groups[0].Name, "an empty name becomes groupN")
}

func TestChangedSchemaDefaultChangesConfig(t *testing.T) {
	var schema map[string]any
	require.NoError(t, json.Unmarshal(readSchema(t), &schema))
	props := schema["properties"].(map[string]any)
	props["min_size"].(map[string]any)["default"] = 123
	props["interval"].(map[string]any)["default"] = "5m"
	props["run_on_start"].(map[string]any)["default"] = false
	groupProps := schema["$defs"].(map[string]any)["group"].(map[string]any)["properties"].(map[string]any)
	groupProps["extensions"].(map[string]any)["default"] = []string{".x"}
	b, err := json.Marshal(schema)
	require.NoError(t, err)

	l, err := NewLoader(b)
	require.NoError(t, err)
	cfg, err := l.Parse([]byte(`{"groups":[{"paths":["/a"]},{"paths":["/b"],"extensions":["y"]}]}`))
	require.NoError(t, err)
	assert.Equal(t, int64(123), cfg.MinSize)
	assert.Equal(t, 5*time.Minute, time.Duration(cfg.Interval))
	assert.False(t, cfg.RunOnStart)
	assert.Equal(t, []string{".x"}, cfg.Groups[0].Extensions)
	assert.Equal(t, []string{".y"}, cfg.Groups[1].Extensions)
}

func jsonNames(t reflect.Type) []string {
	var out []string
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func keys(m map[string]json.RawMessage) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestSchemaMatchesStructs(t *testing.T) {
	var doc schemaDoc
	require.NoError(t, json.Unmarshal(readSchema(t), &doc))
	assert.Equal(t, jsonNames(reflect.TypeFor[Config]()), keys(doc.Properties))
	assert.Equal(t, jsonNames(reflect.TypeFor[Group]()), keys(doc.Defs.Group.Properties))

	top := defaultsOf(t, doc.Properties)
	for _, name := range keys(doc.Properties) {
		if name == "$schema" || name == "groups" {
			continue
		}
		assert.Contains(t, top, name, "every optional top-level key has its default in the schema")
	}
}

func TestNewLoaderErrors(t *testing.T) {
	_, err := NewLoader([]byte("not json"))
	require.ErrorContains(t, err, "parse schema")

	var schema map[string]any
	require.NoError(t, json.Unmarshal(readSchema(t), &schema))
	schema["properties"].(map[string]any)["interval"].(map[string]any)["default"] = 5
	b, err := json.Marshal(schema)
	require.NoError(t, err)
	_, err = NewLoader(b)
	require.ErrorContains(t, err, "schema defaults")

	require.NoError(t, json.Unmarshal(readSchema(t), &schema))
	groupProps := schema["$defs"].(map[string]any)["group"].(map[string]any)["properties"].(map[string]any)
	groupProps["exclude"].(map[string]any)["default"] = "x"
	b, err = json.Marshal(schema)
	require.NoError(t, err)
	_, err = NewLoader(b)
	require.ErrorContains(t, err, "schema group defaults")
}

func TestSchemaKeyAllowed(t *testing.T) {
	cfg, err := Parse([]byte(`{"$schema":"./config.schema.json","groups":[{"paths":["/data"]}]}`))
	require.NoError(t, err)
	assert.Equal(t, "./config.schema.json", cfg.Schema)
}

func TestMinSizeZeroIsKept(t *testing.T) {
	cfg, err := Parse([]byte(`{"min_size":0,"groups":[{"paths":["/data"]}]}`))
	require.NoError(t, err)
	assert.Zero(t, cfg.MinSize)
}

func TestGroupOverrides(t *testing.T) {
	cfg, err := Parse([]byte(testGroupOverridesJson))
	require.NoError(t, err)
	assert.Equal(t, 15*time.Minute, time.Duration(cfg.Interval))
	assert.Equal(t, "/a", cfg.Groups[0].Paths[0])
	assert.Equal(t, int64(99), cfg.GroupMinSize(&cfg.Groups[0]))
	assert.Equal(t, int64(10), cfg.GroupMinSize(&cfg.Groups[1]))
	assert.True(t, cfg.GroupIgnoreOwnership(&cfg.Groups[0]))
	assert.False(t, cfg.GroupIgnoreOwnership(&cfg.Groups[1]))
}

func TestExtensionsNormalized(t *testing.T) {
	cfg, err := Parse([]byte(`{"groups":[{"paths":["/d"],"extensions":["MKV"," .Mp4 ","flac"]}]}`))
	require.NoError(t, err)
	assert.Equal(t, []string{".mkv", ".mp4", ".flac"}, cfg.Groups[0].Extensions)
}

func TestErrors(t *testing.T) {
	cases := map[string]struct {
		json string
		want string
	}{
		"unknown key":    {`{"groups":[{"paths":["/d"]}],"intervl":"1m"}`, `unknown field "intervl"`},
		"no groups":      {`{}`, "at least one group"},
		"empty paths":    {`{"groups":[{"name":"x"}]}`, `group "x": paths must not be empty`},
		"relative path":  {`{"groups":[{"paths":["data"]}]}`, "must be absolute"},
		"bad duration":   {`{"interval":"soon","groups":[{"paths":["/d"]}]}`, "invalid duration"},
		"number dur":     {`{"interval":60,"groups":[{"paths":["/d"]}]}`, "duration must be a string"},
		"zero interval":  {`{"interval":"0s","groups":[{"paths":["/d"]}]}`, "interval must be greater than zero"},
		"zero workers":   {`{"hash_workers":0,"groups":[{"paths":["/d"]}]}`, "hash_workers"},
		"empty ext":      {`{"groups":[{"paths":["/d"],"extensions":["."]}]}`, "empty extension"},
		"bad pattern":    {`{"groups":[{"paths":["/d"],"exclude":["["]}]}`, "bad exclude pattern"},
		"duplicate name": {`{"groups":[{"name":"a","paths":["/d"]},{"name":"a","paths":["/e"]}]}`, "used more than once"},
		"negative size":  {`{"groups":[{"paths":["/d"],"min_size":-1}]}`, "min_size must not be negative"},
		"group key":      {`{"groups":[{"paths":["/d"],"extension":["x"]}]}`, `unknown field "extension"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.json))
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestLoadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"groups":[{"paths":["/d"]}]}`), 0o644))
	cfg, err := testLoader(t).Load(path)
	require.NoError(t, err)
	assert.Len(t, cfg.Groups, 1)
}

func TestLoadMissingFile(t *testing.T) {
	_, err := testLoader(t).Load(filepath.Join(t.TempDir(), "none.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

//go:embed testdata/test-group-overrides.json
var testGroupOverridesJson string
