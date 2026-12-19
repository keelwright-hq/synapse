// Package config loads and validates Synapse workspace files (SYN-12).
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/keelwright-hq/synapse/internal/uri"
	"gopkg.in/yaml.v3"
)

const (
	// CurrentVersion is the only supported synapse.yaml version.
	CurrentVersion = 1
	// DefaultFileName is looked up when Load is given a directory.
	DefaultFileName = "synapse.yaml"
)

// Workspace is a multi-repo Synapse workspace definition.
type Workspace struct {
	Version int    `yaml:"version"`
	Repos   []Repo `yaml:"repos"`
	// CoChange sets the git co-change window for every member (optional).
	CoChange *CoChange `yaml:"cochange,omitempty"`
	// ConfigPath is the absolute path to the loaded yaml (set by Load).
	ConfigPath string `yaml:"-"`
	// ConfigDir is the directory containing the yaml (paths resolve relative to it).
	ConfigDir string `yaml:"-"`
}

// Repo is one workspace member: a logical repo:// name and a local path.
type Repo struct {
	Name string `yaml:"name"`
	Path string `yaml:"path"` // absolute after Load
	// HTTP declares how other members reach this one over HTTP (optional).
	HTTP *HTTP `yaml:"http,omitempty"`
	// CoChange overrides the workspace co-change settings for this member.
	CoChange *CoChange `yaml:"cochange,omitempty"`
}

// CoChange configures git co-change analysis during `synapse index`.
// MaxCommits is how many of the newest multi-file commits are aggregated
// (0 or unset: the built-in default, 500).
type CoChange struct {
	MaxCommits int `yaml:"max_commits,omitempty"`
}

// CoChangeMaxCommits returns the co-change window for a member: the member's
// own setting, else the workspace setting, else 0 (use the default). A member
// that sets max_commits: 0 gets the default even when the workspace sets a
// value; an unset member (no cochange block) inherits the workspace value.
func (ws *Workspace) CoChangeMaxCommits(member string) int {
	if r, err := ws.Lookup(member); err == nil && r.CoChange != nil {
		return r.CoChange.MaxCommits
	}
	if ws.CoChange != nil {
		return ws.CoChange.MaxCommits
	}
	return 0
}

// HTTP tells the binder which client calls target a member: a call whose base
// URL reads one of BaseEnv belongs to this member, and its path is matched
// against this member's routes after GatewayPrefix (a path prefix a gateway
// strips before the request reaches the service) is removed.
//
// Clients are names that code in other members uses to reach this one when
// no URL is in that code: a generated client's type (IPeopleClient,
// PeopleClient) or its registration method (AddPeopleClient), typically from
// a package. A file in another member that uses one of them depends on this
// member.
type HTTP struct {
	BaseEnv       []string `yaml:"base_env"`
	GatewayPrefix string   `yaml:"gateway_prefix,omitempty"`
	Clients       []string `yaml:"clients,omitempty"`
}

// Load reads a synapse.yaml file or a directory containing one.
func Load(path string) (*Workspace, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("config: resolve %q: %w", path, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	file := abs
	if info.IsDir() {
		file = filepath.Join(abs, DefaultFileName)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", file, err)
	}
	var ws Workspace
	if err := yaml.Unmarshal(data, &ws); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", file, err)
	}
	ws.ConfigPath = file
	ws.ConfigDir = filepath.Dir(file)
	if err := ws.validate(); err != nil {
		return nil, err
	}
	return &ws, nil
}

func (ws *Workspace) validate() error {
	if ws.Version != CurrentVersion {
		return fmt.Errorf("config: unsupported version %d (want %d); set version: %d in %s",
			ws.Version, CurrentVersion, CurrentVersion, ws.ConfigPath)
	}
	if len(ws.Repos) == 0 {
		return fmt.Errorf("config: %s must list at least one repo under repos:", ws.ConfigPath)
	}
	if ws.CoChange != nil && ws.CoChange.MaxCommits < 0 {
		return fmt.Errorf("config: cochange.max_commits must be 0 or more in %s", ws.ConfigPath)
	}
	seen := make(map[string]int, len(ws.Repos))
	clientOwner := map[string]string{}
	for i := range ws.Repos {
		r := &ws.Repos[i]
		if r.Name == "" {
			return fmt.Errorf("config: repos[%d] missing name in %s", i, ws.ConfigPath)
		}
		name, err := uri.NormalizeRepo(r.Name)
		if err != nil {
			return fmt.Errorf("config: repos[%d].name %q is invalid: %w (use [A-Za-z0-9._-]+)", i, r.Name, err)
		}
		r.Name = name
		if prev, ok := seen[name]; ok {
			return fmt.Errorf("config: duplicate repo name %q (repos[%d] and repos[%d]); use distinct logical names",
				name, prev, i)
		}
		seen[name] = i

		if r.Path == "" {
			return fmt.Errorf("config: repos[%d] (%s) missing path in %s", i, name, ws.ConfigPath)
		}
		resolved := r.Path
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(ws.ConfigDir, resolved)
		}
		resolved = filepath.Clean(resolved)
		info, err := os.Stat(resolved)
		if err != nil {
			return fmt.Errorf("config: repos[%d] (%s) path %q: %w", i, name, r.Path, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("config: repos[%d] (%s) path %q is not a directory", i, name, resolved)
		}
		r.Path = resolved
		if r.CoChange != nil && r.CoChange.MaxCommits < 0 {
			return fmt.Errorf("config: repos[%d] (%s) cochange.max_commits must be 0 or more", i, name)
		}

		if r.HTTP != nil {
			for j, env := range r.HTTP.BaseEnv {
				env = strings.TrimSpace(env)
				if env == "" {
					return fmt.Errorf("config: repos[%d] (%s) http.base_env[%d] is empty", i, name, j)
				}
				r.HTTP.BaseEnv[j] = env
			}
			if p := r.HTTP.GatewayPrefix; p != "" {
				if !strings.HasPrefix(p, "/") {
					return fmt.Errorf("config: repos[%d] (%s) http.gateway_prefix %q must start with /", i, name, p)
				}
				r.HTTP.GatewayPrefix = strings.TrimRight(p, "/")
			}
			for j, c := range r.HTTP.Clients {
				c = strings.TrimSpace(c)
				if c == "" {
					return fmt.Errorf("config: repos[%d] (%s) http.clients[%d] is empty", i, name, j)
				}
				if strings.ContainsAny(c, " .<>,") {
					return fmt.Errorf("config: repos[%d] (%s) http.clients[%d] %q must be a bare type or method name (IPeopleClient, AddPeopleClient)", i, name, j, c)
				}
				if prev, ok := clientOwner[c]; ok && prev != name {
					return fmt.Errorf("config: http.clients name %q is listed by both %s and %s; a client name must belong to one member", c, prev, name)
				}
				clientOwner[c] = name
				r.HTTP.Clients[j] = c
			}
		}
	}
	return nil
}

// RepoRoots returns a map of logical repo name → absolute filesystem root.
func (ws *Workspace) RepoRoots() map[string]string {
	out := make(map[string]string, len(ws.Repos))
	for _, r := range ws.Repos {
		out[r.Name] = r.Path
	}
	return out
}

// Lookup returns the member with the given logical name.
func (ws *Workspace) Lookup(name string) (Repo, error) {
	name, err := uri.NormalizeRepo(name)
	if err != nil {
		return Repo{}, err
	}
	for _, r := range ws.Repos {
		if r.Name == name {
			return r, nil
		}
	}
	return Repo{}, fmt.Errorf("config: repo %q is not a workspace member", name)
}
