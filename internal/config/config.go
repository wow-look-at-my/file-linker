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
	Extensions []string `json:"extensions,omitempty"`
	Exclude    []string `json:"exclude,omitempty"`
	MinSize    *int64   `json:"min_size,omitempty"`
	// IgnoreOwnership lets files with a different uid, gid or mode link together.
	IgnoreOwnership *bool `json:"ignore_ownership,omitempty"`
}

// Config is the whole config file.
type Config struct {
	Interval        Duration `json:"interval"`
	RunOnStart      *bool    `json:"run_on_start,omitempty"`
	DryRun          bool     `json:"dry_run"`
	MinSize         int64    `json:"min_size"`
	IgnoreOwnership bool     `json:"ignore_ownership"`
	HashWorkers     int      `json:"hash_workers"`
	CacheFile       string   `json:"cache_file,omitempty"`
	Groups          []Group  `json:"groups"`
}

const (
	DefaultInterval    = Duration(time.Hour)
	DefaultMinSize     = 4096
	DefaultHashWorkers = 2
)

// Load reads, defaults and checks the config at path.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Parse decodes b, sets defaults and checks the result. Unknown keys are an error.
func Parse(b []byte) (*Config, error) {
	cfg := Config{Interval: DefaultInterval, MinSize: -1, HashWorkers: DefaultHashWorkers}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if cfg.MinSize < 0 {
		cfg.MinSize = DefaultMinSize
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

// ShouldRunOnStart tells if the daemon scans at once at start. The default is true.
func (c *Config) ShouldRunOnStart() bool {
	return c.RunOnStart == nil || *c.RunOnStart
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
