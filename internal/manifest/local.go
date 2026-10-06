package manifest

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Local is a repo's local-dev profile: domains, env, install/migrate steps and
// the processes `zenify dev` runs. Absent in the manifest means Repo.Local is nil.
type Local struct {
	Domains    []Domain      `yaml:"domains"`
	Env        *EnvSpec      `yaml:"env"`
	Needs      []string      `yaml:"needs"`
	Requires   []string      `yaml:"requires"`
	Install    []string      `yaml:"install"`
	Rebuild    []string      `yaml:"rebuild"`
	InstallEnv []string      `yaml:"installEnv"` // env var names only, never values
	Migrate    []MigrateStep `yaml:"migrate"`
	Run        []RunEntry    `yaml:"run"`
}

// Domain is one <name>.zenify.test site served for the repo.
type Domain struct {
	Name   string  `yaml:"name"`
	Port   int     `yaml:"port"`
	Vite   bool    `yaml:"vite"`
	Routes []Route `yaml:"routes"`
	Prefix string  `yaml:"prefix"`
}

// Route sends a path prefix of a domain to another upstream port.
type Route struct {
	Path string `yaml:"path"`
	Port int    `yaml:"port"`
}

// EnvSpec describes the env file the kit writes for the repo.
type EnvSpec struct {
	File   string              `yaml:"file"`
	From   string              `yaml:"from"`
	Format string              `yaml:"format"` // "dotenv" | "yaml"
	Set    map[string]EnvValue `yaml:"set"`
}

// EnvValue is one env assignment: a literal string, or a mapping with
// local+peer, secret, or lanIP.
type EnvValue struct {
	Literal *string
	Local   string
	Peer    string
	Secret  string
	LANPort int
}

// UnmarshalYAML accepts a scalar (Literal) or a mapping.
func (v *EnvValue) UnmarshalYAML(n *yaml.Node) error {
	switch n.Kind {
	case yaml.ScalarNode:
		s := n.Value
		*v = EnvValue{Literal: &s}
		return nil
	case yaml.MappingNode:
		var m struct {
			Local  string `yaml:"local"`
			Peer   string `yaml:"peer"`
			Secret string `yaml:"secret"`
			LANIP  int    `yaml:"lanIP"`
		}
		if err := n.Decode(&m); err != nil {
			return err
		}
		*v = EnvValue{Local: m.Local, Peer: m.Peer, Secret: m.Secret, LANPort: m.LANIP}
		return nil
	}
	return fmt.Errorf("line %d: env value must be a string or a mapping", n.Line)
}

// MigrateStep is a command run when its condition holds.
type MigrateStep struct {
	When string `yaml:"when"` // "always" | "no-table:<name>" | "has-table:<name>"
	Cmd  string `yaml:"cmd"`
}

// RunEntry is one process `zenify dev` starts.
type RunEntry struct {
	Name   string            `yaml:"name"`
	Cmd    string            `yaml:"cmd"`
	Cwd    string            `yaml:"cwd"`
	Port   int               `yaml:"port"`
	Env    map[string]string `yaml:"env"`
	Manual bool              `yaml:"manual"`
	Risk   []string          `yaml:"risk"`
}

// mergeLocal applies an overlay's local fields onto base: domain/run entries
// match by Name (port, cmd), env.set keys override or add.
func mergeLocal(base *Local, o *Local) {
	for _, od := range o.Domains {
		for i := range base.Domains {
			if base.Domains[i].Name == od.Name && od.Port != 0 {
				base.Domains[i].Port = od.Port
			}
		}
	}
	for _, or := range o.Run {
		for i := range base.Run {
			if base.Run[i].Name != or.Name {
				continue
			}
			if or.Port != 0 {
				base.Run[i].Port = or.Port
			}
			if or.Cmd != "" {
				base.Run[i].Cmd = or.Cmd
			}
		}
	}
	if o.Env != nil && len(o.Env.Set) > 0 {
		if base.Env == nil {
			base.Env = &EnvSpec{}
		}
		if base.Env.Set == nil {
			base.Env.Set = map[string]EnvValue{}
		}
		for k, v := range o.Env.Set {
			base.Env.Set[k] = v
		}
	}
}
