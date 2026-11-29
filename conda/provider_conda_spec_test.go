package conda

import (
	"reflect"
	"testing"
)

func TestProviderCondaNamesAndEpochVersions(t *testing.T) {
	for _, spec := range []string{"g++_linux-64", "gtk+", "demo=1!2.3"} {
		plan := providerPlanYaml{SchemaVersion: 1, Layers: []ProviderLayerYaml{{
			Provider: "rattler", Channels: []string{"conda-forge"}, Packages: []string{spec},
		}}}
		if err := plan.validate(); err != nil {
			t.Errorf("valid Conda spec %q rejected: %v", spec, err)
		}
	}
	for _, spec := range []string{"demo https://example.test/channel", "demo --channel=evil"} {
		plan := providerPlanYaml{SchemaVersion: 1, Layers: []ProviderLayerYaml{{
			Provider: "rattler", Channels: []string{"conda-forge"}, Packages: []string{spec},
		}}}
		if err := plan.validate(); err == nil {
			t.Errorf("invalid package option %q accepted", spec)
		}
	}
}

func TestProviderCondaPlusNameFreezeRoundTrip(t *testing.T) {
	original := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{
		{Provider: "rattler", Channels: []string{"conda-forge"}, Packages: []string{"g++_linux-64", "gtk+"}},
	}}}
	frozen := original.FreezeDependencies(dependencies{
		{Name: "g++_linux-64", Version: "1.0", Origin: "conda-forge"},
		{Name: "gtk+", Version: "2.0", Origin: "conda-forge"},
	})
	serialized, err := frozen.AsYaml()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := CondaYamlFrom([]byte(serialized))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"g++_linux-64=1.0", "gtk+=2.0"}
	if !reflect.DeepEqual(decoded.ProviderPlan.Layers[0].Packages, want) {
		t.Fatalf("round trip packages %v, want %v", decoded.ProviderPlan.Layers[0].Packages, want)
	}
}
