package conda

import (
	"strings"
	"testing"
)

func TestProviderUVExactVersion(t *testing.T) {
	for _, version := range []string{"0.13.13", "9.8.7"} {
		plan := providerPlanYaml{SchemaVersion: 1, Layers: []ProviderLayerYaml{
			{Provider: "uv-runtime", Version: version, Packages: []string{"python=3.13.11"}},
			{Provider: "uv", Packages: []string{"demo==1.0"}},
		}}
		if err := plan.validate(); err != nil {
			t.Fatal(err)
		}
		if plan.Layers[1].Version != version {
			t.Fatalf("uv did not inherit runtime tool version: %+v", plan.Layers)
		}
	}
	for _, version := range []string{"latest", ">=0.13.13", "0.13", "v0.13.13"} {
		plan := providerPlanYaml{SchemaVersion: 1, Layers: []ProviderLayerYaml{{Provider: "uv-runtime", Version: version, Packages: []string{"python=3.13.11"}}}}
		if err := plan.validate(); err == nil {
			t.Fatalf("accepted nonexact version %q", version)
		}
	}
}

func TestProviderUVVersionShorthand(t *testing.T) {
	for _, actions := range []bool{false, true} {
		dependencies := "[python=3.13.11, {pip: [demo==1.0]}]"
		if actions {
			dependencies = "{conda-forge: [python=3.13.11], pypi: [demo==1.0]}"
		}
		data := []byte("schema-version: 1\npackage-managers: {conda: uv-runtime, pypi: uv}\nuv-version: 0.13.13\ndependencies: " + dependencies + "\n")
		plan, err := normalizeShorthand(data, actions, false)
		if err != nil {
			t.Fatal(err)
		}
		if err = plan.validate(); err != nil {
			t.Fatal(err)
		}
		for _, layer := range plan.Layers {
			if layer.Version != "0.13.13" {
				t.Fatalf("pin missing from shorthand: %+v", layer)
			}
		}
	}
	_, err := normalizeShorthand([]byte("schema-version: 1\npackage-managers: {conda: micromamba, pypi: pip}\nuv-version: 0.13.13\ndependencies: [python=3.13.11]\n"), false, false)
	if err == nil || !strings.Contains(err.Error(), "UV provider") {
		t.Fatalf("unused uv pin was not rejected: %v", err)
	}
}

func TestProviderUVLockPinValidation(t *testing.T) {
	lock := &UVToolLock{Version: "0.13.13", Target: uvPlatformTarget(), ArchiveSHA256: strings.Repeat("a", 64), BinarySHA256: strings.Repeat("b", 64)}
	plan := providerPlanYaml{SchemaVersion: 1, Layers: []ProviderLayerYaml{
		{Provider: "uv-runtime", ToolLock: lock, Packages: []string{"python=3.13.11"}},
		{Provider: "uv", Packages: []string{"demo==1.0"}},
	}}
	if err := plan.validate(); err != nil {
		t.Fatal(err)
	}
	if plan.Layers[1].ToolLock != lock || plan.Layers[1].Version != lock.Version {
		t.Fatal("single-target lock inheritance changed")
	}
	plan.Layers[1].ToolLock = nil
	plan.Layers[1].Version = "0.13.12"
	if err := plan.validate(); err == nil {
		t.Fatal("version disagreed with inherited lock")
	}
	plan.Layers[1].Version = lock.Version
	plan.Layers[0].Version = "0.13.12"
	if err := plan.validate(); err == nil {
		t.Fatal("version/lock disagreement accepted")
	}
	plan.Layers[0].Version = lock.Version
	lock.Target = "unsupported-other-target"
	if err := plan.validate(); err == nil {
		t.Fatal("single-target lock accepted on a different platform")
	}
}

func TestProviderLayerPinStatusMarksNonDefaultBareVersions(t *testing.T) {
	if got := providerLayerPinStatus(ProviderLayer{Provider: "uv-runtime", Version: "0.9.26"}); got != "release default" {
		t.Fatalf("default uv-runtime status = %q", got)
	}
	if got := providerLayerPinStatus(ProviderLayer{Provider: "uv-runtime", Version: "0.13.13"}); !strings.Contains(got, "operator pin") {
		t.Fatalf("non-default bare uv-runtime status = %q", got)
	}
	if got := providerLayerPinStatus(ProviderLayer{Provider: "uv", Version: "0.9.18"}); !strings.Contains(got, "operator pin") {
		t.Fatalf("non-default bare uv status = %q", got)
	}
}
