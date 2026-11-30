package htfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/joshyorko/rcc/conda"
)

type restoreProbe struct {
	MutableLibrary
	available  map[string]bool
	restored   []string
	records    int
	restoreErr error
}

func (p *restoreProbe) HasBlueprint(key []byte) bool { return p.available[string(key)] }
func (p *restoreProbe) RestoreTo(key []byte, _ string, _ string, _ string, _ bool) (string, error) {
	p.restored = append(p.restored, string(key))
	return "", p.restoreErr
}
func (p *restoreProbe) Record(_ []byte) error { p.records++; return nil }

func TestRestoreOrderedProviderLayers(t *testing.T) {
	const blueprint = "rcc:\n  schema-version: 1\n  layers:\n    - provider: micromamba\n      version: 2.10.0\n      channels: [conda-forge]\n      packages: [python=3.12]\n    - provider: pip\n      version: 25.0.1\n      packages: [demo==1]\n    - provider: uv\n      version: 0.9.26\n      packages: [other==1]\ndependencies: rcc-provider-plan-v1\n"
	keysFor := func(yaml string) []string {
		t.Helper()
		env, err := conda.ReadPackageCondaYamlFromContents([]byte(yaml), "package.yaml", false)
		if err != nil {
			t.Fatal(err)
		}
		keys, err := env.ProviderLayerKeys()
		if err != nil {
			t.Fatal(err)
		}
		for i := range keys {
			keys[i] = "rcc-provider-layer-v1:" + keys[i]
		}
		return keys
	}
	keys := keysFor(blueprint)
	changed := strings.Replace(blueprint, "demo==1", "demo==2", 1)
	changedKeys := keysFor(changed)
	if len(keys) != 3 || keys[0] != changedKeys[0] || keys[1] == changedKeys[1] || keys[2] == changedKeys[2] {
		t.Fatal("changing second layer must retain only the first prefix")
	}
	for _, tc := range []struct {
		name, yaml string
		available  []string
		restoreErr error
		want       conda.SkipLayer
		restored   string
	}{
		{"longest available", blueprint, []string{keys[0], keys[1], keys[2]}, nil, conda.SkipError + 3, keys[2]},
		{"changed second", changed, keys, nil, conda.SkipError + 1, keys[0]},
		{"restore failure", blueprint, keys, errors.New("restore failed"), conda.SkipError, keys[2]},
		{"cache miss", blueprint, nil, nil, conda.SkipNoLayers, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			identity := filepath.Join(dir, "identity.yaml")
			if err := os.WriteFile(identity, []byte(tc.yaml), 0600); err != nil {
				t.Fatal(err)
			}
			p := &restoreProbe{available: make(map[string]bool), restoreErr: tc.restoreErr}
			for _, key := range tc.available {
				p.available[key] = true
			}
			if got := RestoreLayersTo(p, identity, dir); got != tc.want {
				t.Fatalf("skip = %v, want %v", got, tc.want)
			}
			if tc.restored == "" {
				if len(p.restored) != 0 {
					t.Fatalf("unexpected restore: %v", p.restored)
				}
			} else if len(p.restored) != 1 || p.restored[0] != tc.restored {
				t.Fatalf("restored = %v, want %s", p.restored, tc.restored)
			}
			if p.records != 0 {
				t.Fatalf("restore recorded %d blueprints", p.records)
			}
		})
	}
}
