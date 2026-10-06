// Package infra models the docker infrastructure behind `zenify local`:
// the service catalog, service selection and dependency resolution.
package infra

import (
	"fmt"
	"sort"

	"gopkg.in/yaml.v3"

	"github.com/ZenifyAIContactCenter/zenify-kit/internal/manifest"
)

// Service is one infra service in the catalog.
type Service struct {
	Name     string            `yaml:"name"`
	Required bool              `yaml:"required"`
	Default  bool              `yaml:"default"`
	Needs    []string          `yaml:"needs"`
	Domains  []manifest.Domain `yaml:"domains"`
	Ports    []int             `yaml:"ports"`
}

// Catalog is the embedded service list plus the secret names the kit manages.
type Catalog struct {
	Services []Service `yaml:"services"`
	Secrets  []string  `yaml:"secrets"`
}

// LoadCatalog parses the embedded catalog.yaml and checks it is self-consistent.
func LoadCatalog() (Catalog, error) {
	var c Catalog
	if err := yaml.Unmarshal(catalogYAML, &c); err != nil {
		return Catalog{}, fmt.Errorf("parse infra catalog: %w", err)
	}
	seen := map[string]bool{}
	for _, s := range c.Services {
		if seen[s.Name] {
			return Catalog{}, fmt.Errorf("infra catalog: duplicate service %q", s.Name)
		}
		seen[s.Name] = true
	}
	for _, s := range c.Services {
		for _, n := range s.Needs {
			if !seen[n] {
				return Catalog{}, fmt.Errorf("infra catalog: %q needs unknown service %q", s.Name, n)
			}
		}
	}
	return c, nil
}

// Names returns every service name, sorted.
func (c Catalog) Names() []string {
	out := make([]string, 0, len(c.Services))
	for _, s := range c.Services {
		out = append(out, s.Name)
	}
	sort.Strings(out)
	return out
}

func (c Catalog) service(name string) (Service, bool) {
	for _, s := range c.Services {
		if s.Name == name {
			return s, true
		}
	}
	return Service{}, false
}
