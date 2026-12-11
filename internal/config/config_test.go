package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaults(t *testing.T) {
	cfg, err := Parse([]byte(`{"groups":[{"paths":["/data"]}]}`))
	require.NoError(t, err)
	assert.Equal(t, time.Hour, time.Duration(cfg.Interval))
	assert.Equal(t, int64(DefaultMinSize), cfg.MinSize)
	assert.Equal(t, DefaultHashWorkers, cfg.HashWorkers)
	assert.True(t, cfg.ShouldRunOnStart())
	assert.False(t, cfg.DryRun)
	assert.Equal(t, "group0", cfg.Groups[0].Name)
}

func TestMinSizeZeroIsKept(t *testing.T) {
	cfg, err := Parse([]byte(`{"min_size":0,"groups":[{"paths":["/data"]}]}`))
	require.NoError(t, err)
	assert.Zero(t, cfg.MinSize)
}

func TestGroupOverrides(t *testing.T) {
	cfg, err := Parse([]byte(`{
		"interval": "15m",
		"min_size": 10,
		"groups": [
			{"name": "a", "paths": ["/a/"], "min_size": 99, "ignore_ownership": true},
			{"name": "b", "paths": ["/b"]}
		]
	}`))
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
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(tc.json))
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestLoadExampleConfig(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "config.example.json"))
	require.NoError(t, err)
	assert.NotEmpty(t, cfg.Groups)
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "none.json"))
	require.ErrorIs(t, err, os.ErrNotExist)
}
