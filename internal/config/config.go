// Package config loads and checks the JSON config file.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/wow-look-at-my/go-containers/set"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Duration is a time.Duration that reads a Go duration string such as "30m".
type Duration time.Duration

func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("duration must be a string such as \"30m\": %w", err)
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).String())
}

// Group is one set of directories. Files link only to other files of the same group.
type Group struct {
	Name       string   `json:"name"`
	Paths      []string `json:"paths"`
	Extensions []string `json:"extensions"`
	Exclude    []string `json:"exclude"`
	MinSize    *int64   `json:"min_size,omitempty"`
	// IgnoreOwnership lets files with a different uid, gid or mode link together.
	IgnoreOwnership *bool `json:"ignore_ownership,omitempty"`
}

// Config is the whole config file.
type Config struct {
	Schema          string   `json:"$schema,omitempty"`
	Interval        Duration `json:"interval"`
	RunOnStart      bool     `json:"run_on_start"`
	DryRun          bool     `json:"dry_run"`
	MinSize         int64    `json:"min_size"`
	IgnoreOwnership bool     `json:"ignore_ownership"`
	HashWorkers     int      `json:"hash_workers"`
	CacheFile       string   `json:"cache_file"`
	Groups          []Group  `json:"groups"`
}

// Loader reads config files. Its defaults come from the "default" values of the JSON schema.
type Loader struct {
	defaults      []byte
	groupDefaults []byte
}

type schemaProps struct {
	Properties map[string]struct {
		Default json.RawMessage `json:"default"`
	} `json:"properties"`
}

// NewLoader makes a Loader from the JSON schema in schema.
// It fails when a schema default does not fit the Config or Group struct.
func NewLoader(schema []byte) (*Loader, error) {
	var s struct {
		schemaProps
		Defs struct {
			Group schemaProps `json:"group"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(schema, &s); err != nil {
		return nil, fmt.Errorf("parse schema: %w", err)
	}
	l := &Loader{}
	var err error
	if l.defaults, err = collectDefaults(s.schemaProps, &Config{}); err != nil {
		return nil, fmt.Errorf("schema defaults: %w", err)
	}
	if l.groupDefaults, err = collectDefaults(s.Defs.Group, &Group{}); err != nil {
		return nil, fmt.Errorf("schema group defaults: %w", err)
	}
	return l, nil
}

// collectDefaults makes one JSON object of the defaults in p, and checks that it decodes into target.
func collectDefaults(p schemaProps, target any) ([]byte, error) {
	m := map[string]json.RawMessage{}
	for name, prop := range p.Properties {
		if prop.Default != nil {
			m[name] = prop.Default
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if err := decodeStrict(b, target); err != nil {
		return nil, err
	}
	return b, nil
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Load reads, defaults and checks the config at path.
func (l *Loader) Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return l.Parse(b)
}

// Parse decodes b over the schema defaults and checks the result. Unknown keys are an error.
func (l *Loader) Parse(b []byte) (*Config, error) {
	var cfg Config
	if err := json.Unmarshal(l.defaults, &cfg); err != nil {
		return nil, err
	}
	if err := decodeStrict(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	// The decode above makes each group from zero, so decode each group again over the group defaults.
	var raw struct {
		Groups []json.RawMessage `json:"groups"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	for i, rg := range raw.Groups {
		var g Group
		if err := json.Unmarshal(l.groupDefaults, &g); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(rg, &g); err != nil {
			return nil, fmt.Errorf("parse config: group %d: %w", i, err)
		}
		cfg.Groups[i] = g
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) validate() error {
	var errs []error
	if c.Interval <= 0 {
		errs = append(errs, errors.New("interval must be greater than zero"))
	}
	if c.HashWorkers < 1 {
		errs = append(errs, errors.New("hash_workers must be 1 or more"))
	}
	if len(c.Groups) == 0 {
		errs = append(errs, errors.New("groups: at least one group is required"))
	}
	seen := set.New[string]()
	for i := range c.Groups {
		g := &c.Groups[i]
		if g.Name == "" {
			g.Name = fmt.Sprintf("group%d", i)
		}
		if seen.Contains(g.Name) {
			errs = append(errs, fmt.Errorf("group %q: the name is used more than once", g.Name))
		}
		seen.Add(g.Name)
		if len(g.Paths) == 0 {
			errs = append(errs, fmt.Errorf("group %q: paths must not be empty", g.Name))
		}
		for j, p := range g.Paths {
			if !filepath.IsAbs(p) {
				errs = append(errs, fmt.Errorf("group %q: path %q must be absolute", g.Name, p))
				continue
			}
			g.Paths[j] = filepath.Clean(p)
		}
		for j, e := range g.Extensions {
			e = strings.ToLower(strings.TrimSpace(e))
			if e == "" || e == "." {
				errs = append(errs, fmt.Errorf("group %q: empty extension", g.Name))
				continue
			}
			if !strings.HasPrefix(e, ".") {
				e = "." + e
			}
			g.Extensions[j] = e
		}
		for _, pat := range g.Exclude {
			if _, err := filepath.Match(pat, ""); err != nil {
				errs = append(errs, fmt.Errorf("group %q: bad exclude pattern %q: %w", g.Name, pat, err))
			}
		}
		if g.MinSize != nil && *g.MinSize < 0 {
			errs = append(errs, fmt.Errorf("group %q: min_size must not be negative", g.Name))
		}
	}
	return errors.Join(errs...)
}

// GroupMinSize gives the minimum file size for g.
func (c *Config) GroupMinSize(g *Group) int64 {
	if g.MinSize != nil {
		return *g.MinSize
	}
	return c.MinSize
}

// GroupIgnoreOwnership tells if g links files with a different uid, gid or mode.
func (c *Config) GroupIgnoreOwnership(g *Group) bool {
	if g.IgnoreOwnership != nil {
		return *g.IgnoreOwnership
	}
	return c.IgnoreOwnership
}
