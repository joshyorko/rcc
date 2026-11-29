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
