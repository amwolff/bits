// Package plugin registers widower as a golangci-lint module plugin.
// Import it for its side effect, as golangci-lint custom does with the
// import path given in .custom-gcl.yml.
package plugin

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"

	"github.com/amwolff/bits/widower"
)

func init() {
	register.Plugin("widower", New)
}

// New returns the plugin for the settings under
// linters.settings.custom.widower.settings in .golangci.yml. Unknown
// keys and unusable values are errors.
func New(settings any) (register.LinterPlugin, error) {
	s, err := decodeSettings(settings)
	if err != nil {
		return nil, fmt.Errorf("widower: %w", err)
	}
	return &plugin{s: s}, nil
}

// decodeSettings decodes settings onto the defaults.
func decodeSettings(settings any) (widower.Settings, error) {
	s := widower.DefaultSettings()
	b, err := json.Marshal(settings)
	if err != nil {
		return s, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, err
	}
	return s, s.Validate()
}

type plugin struct {
	s widower.Settings
}

func (p *plugin) BuildAnalyzers() ([]*analysis.Analyzer, error) {
	return []*analysis.Analyzer{widower.NewAnalyzer(p.s)}, nil
}

func (p *plugin) GetLoadMode() string {
	return register.LoadModeSyntax
}
