package plugin

import "testing"

func TestNew(t *testing.T) {
	for _, c := range []struct {
		settings any
		ok       bool
	}{
		{nil, true},
		{map[string]any{"line-length": 100, "tab-width": 8, "max-overflow": 0}, true},
		{map[string]any{"line-width": 100}, false},
		{map[string]any{"line-length": 0}, false},
	} {
		if _, err := New(c.settings); (err == nil) != c.ok {
			t.Errorf("New(%v) = %v, want ok = %v", c.settings, err, c.ok)
		}
	}
}
