package conda

import (
	"reflect"
	"strings"
	"testing"

	"github.com/joshyorko/rcc/common"
)

func TestProviderFreezeSerializesResolvedOrderedLayers(t *testing.T) {
	original := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{
		{Provider: "rattler", Version: "0.1.0", Channels: []string{"conda-forge"}, Packages: []string{"python>=3.10", "shared"}},
		{Provider: "uv", Version: "0.9.26", Packages: []string{"shared>=1", "Demo-Pkg>=2"}},
		{Provider: "pip", Version: "25.0.1", Packages: []string{"other"}},
	}}}
	original.ProviderPlan.Layers[0].Policy = "profile-on-producer"
	fixed := dependencies{{Name: "python", Version: "3.12.4", Origin: "conda-forge"}, {Name: "shared", Version: "2", Origin: "conda-forge"}, {Name: "shared", Version: "3", Origin: "pypi"}, {Name: "demo_.pkg", Version: "4", Origin: "pypi"}, {Name: "other", Version: "5", Origin: "pypi"}}
	want := [][]string{{"python=3.12.4", "shared=2"}, {"shared==3", "Demo-Pkg==4"}, {"other==5"}}
	check := func(t *testing.T, frozen *Environment) {
		t.Helper()
		serialized, err := frozen.AsYaml()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(serialized, "resolution-policy:") || original.ProviderPlan.Layers[0].Policy != "profile-on-producer" {
			t.Fatal("freeze must clear the derived policy only on the exported copy")
		}
		decoded, err := CondaYamlFrom([]byte(serialized))
		if err != nil {
			t.Fatal(err)
		}
		for i, layer := range decoded.ProviderPlan.Layers {
			if !reflect.DeepEqual(layer.Packages, want[i]) {
				t.Fatalf("layer %d: %v", i, layer.Packages)
			}
		}
	}
	t.Run("listing", func(t *testing.T) { check(t, original.FreezeDependencies(fixed)) })
	t.Run("wanted", func(t *testing.T) {
		frozen, ok := original.FromDependencies(fixed)
		if !ok {
			t.Fatal("resolved packages reported missing")
		}
		check(t, frozen)
	})
	if original.ProviderPlan.Layers[0].Packages[0] != "python>=3.10" {
		t.Fatal("original plan mutated")
	}
	frozen, ok := original.FromDependencies(fixed[:1])
	if ok || frozen.ProviderPlan.Layers[1].Packages[0] != "shared>=1" {
		t.Fatal("missing packages must remain and be reported")
	}
}

func TestProviderFreezeInventoryAndVerificationScope(t *testing.T) {
	env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{
		{Provider: "micromamba", Packages: []string{"Python", "Conda_Pkg"}},
		{Provider: "uv", Packages: []string{"direct"}},
		{Provider: "pip", Packages: []string{"last"}},
	}}}
	fixed := dependencies{{Name: "python", Version: "3.12.4", Origin: "conda"}, {Name: "conda_pkg", Version: "1", Origin: "conda"}, {Name: "transitive", Version: "2", Origin: "conda"}, {Name: "conda.pkg", Version: "9", Origin: "pypi"}, {Name: "direct", Version: "3", Origin: "pypi"}, {Name: "last", Version: "4", Origin: "pypi"}, {Name: "extra", Version: "5", Origin: "pypi"}}
	prefix := t.TempDir()
	if err := recordPyPILayer(prefix, 1, []string{"direct", "extra"}); err != nil {
		t.Fatal(err)
	}
	frozen, err := env.FreezeInstalledDependencies(prefix, fixed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.FreezeDependencies(fixed).AsYaml(); err == nil {
		t.Fatal("ambiguous transitive ownership must not produce a reordered freeze")
	}
	want := [][]string{{"Python=3.12.4", "Conda_Pkg=1", "transitive=2"}, {"direct==3", "extra==5"}, {"last==4"}}
	for i, layer := range frozen.ProviderPlan.Layers {
		if !reflect.DeepEqual(layer.Packages, want[i]) {
			t.Fatalf("layer %d: %v", i, layer.Packages)
		}
	}
	checked, ok := env.FromDependencies(fixed)
	if !ok || len(checked.ProviderPlan.Layers[0].Packages) != 2 || len(checked.ProviderPlan.Layers[2].Packages) != 1 {
		t.Fatal("verification must only retain requested packages")
	}
	legacy := (&Environment{}).FreezeDependencies(fixed)
	if len(legacy.Conda) != 3 || len(legacy.Pip) != 4 {
		t.Fatalf("legacy inventory changed: %d %d", len(legacy.Conda), len(legacy.Pip))
	}
}

func TestProviderFreezeUnrepresentableInventory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		plan  *ProviderPlan
		fixed dependencies
	}{
		{"no pypi layer", &ProviderPlan{Layers: []ProviderLayer{{Provider: "micromamba", Packages: []string{"python"}}}}, dependencies{{Name: "python", Version: "3.12.4", Origin: "conda"}, {Name: "extra", Version: "1", Origin: "pypi"}}},
		{"uv runtime conda package", &ProviderPlan{Layers: []ProviderLayer{{Provider: "uv-runtime", Packages: []string{"python=3.12.4"}}}}, dependencies{{Name: "extra", Version: "1", Origin: "conda"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := (&Environment{ProviderPlan: tc.plan}).FreezeDependencies(tc.fixed).AsYaml(); err == nil {
				t.Fatal("expected explicit serialization error")
			}
		})
	}
	uv := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "uv-runtime", Packages: []string{"python=3.12.4"}}, {Provider: "uv", Packages: []string{"direct"}}}}}
	frozen := uv.FreezeDependencies(dependencies{{Name: "direct", Version: "1", Origin: "pypi"}, {Name: "extra", Version: "2", Origin: "pypi"}})
	if _, err := frozen.AsYaml(); err != nil || len(frozen.ProviderPlan.Layers[0].Packages) != 1 || len(frozen.ProviderPlan.Layers[1].Packages) != 2 {
		t.Fatalf("uv inventory: %v", err)
	}
}

func TestFreezeOwnerDistributions(t *testing.T) {
	for _, owner := range []string{"uv-runtime", "micromamba", "rattler"} {
		for _, installers := range [][]string{nil, {"uv"}, {"pip", "uv"}} {
			t.Run(strings.Join(append([]string{owner}, installers...), "-"), func(t *testing.T) {
				prefix := t.TempDir()
				layers := []ProviderLayer{{Provider: owner, Packages: []string{"python=3.12.11"}}}
				fixed := dependencies{{Name: "pip", Version: "24.3.1", Origin: "pypi"}}
				ownerNames := []string{"pip"}
				if owner != "uv-runtime" {
					layers[0].Packages = append(layers[0].Packages, "pytorch=2.5")
					fixed = append(fixed, &dependency{Name: "pytorch", Version: "2.5", Origin: "conda"}, &dependency{Name: "torch", Version: "2.5", Origin: "pypi"})
					ownerNames = append(ownerNames, "torch")
				}
				if err := recordPyPILayer(prefix, 0, ownerNames); err != nil {
					t.Fatal(err)
				}
				for i, installer := range installers {
					dist := "demo-" + installer
					layers = append(layers, ProviderLayer{Provider: installer, Packages: []string{dist}})
					fixed = append(fixed, &dependency{Name: dist, Version: "1", Origin: "pypi"})
					if err := recordPyPILayer(prefix, i+1, []string{dist, dist}); err != nil {
						t.Fatal(err)
					}
				}
				env := &Environment{ProviderPlan: &ProviderPlan{Layers: layers}}
				frozen, err := env.FreezeInstalledDependencies(prefix, fixed)
				if err != nil {
					t.Fatal(err)
				}
				for i, layer := range frozen.ProviderPlan.Layers {
					if len(layer.Packages) != len(layers[i].Packages) {
						t.Fatalf("layer %d contains unexpected packages: %v", i, layer.Packages)
					}
				}
				fixed = append(fixed, &dependency{Name: "post-install-extra", Version: "1", Origin: "pypi"})
				if _, err := env.FreezeInstalledDependencies(prefix, fixed); err == nil {
					t.Fatal("post-install addition was attributed to an installer")
				}
			})
		}
	}
}

func TestCatalogFingerprintsProviderAndLegacyIdentity(t *testing.T) {
	legacy := &Environment{Conda: []*Dependency{AsDependency("python=3.12")}, PostInstall: []string{"echo ready"}}
	legacyHashes, err := legacy.CatalogFingerprints()
	if err != nil {
		t.Fatal(err)
	}
	wantLegacy := legacy.FingerprintLayers()
	if !reflect.DeepEqual(legacyHashes, wantLegacy[:]) {
		t.Fatalf("legacy identity changed: %v", legacyHashes)
	}

	provider := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{
		{Provider: "rattler", Version: "0.1.0", Channels: []string{"conda-forge"}, Packages: []string{"python=3.12"}},
		{Provider: "pip", Version: "25.0.1", Packages: []string{"demo==1"}},
	}}}
	providerHashes, err := provider.CatalogFingerprints()
	if err != nil {
		t.Fatal(err)
	}
	keys, err := provider.ProviderLayerKeys()
	if err != nil {
		t.Fatal(err)
	}
	if len(providerHashes) != 2 || providerHashes[0] != common.BlueprintHash([]byte("rcc-provider-layer-v1:"+keys[0])) {
		t.Fatalf("provider catalog prefix identity mismatch: %v", providerHashes)
	}
	provider.PostInstall = []string{"echo ready"}
	withPostInstall, err := provider.CatalogFingerprints()
	if err != nil {
		t.Fatal(err)
	}
	if len(withPostInstall) != 3 || withPostInstall[0] != providerHashes[0] || withPostInstall[1] != common.BlueprintHash([]byte("rcc-provider-layer-v1:"+keys[1])) {
		t.Fatalf("post-install identities mismatch: %v", withPostInstall)
	}
}
