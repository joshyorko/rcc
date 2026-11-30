package conda_test

import (
	"strings"
	"testing"

	"github.com/joshyorko/rcc/common"
	"github.com/joshyorko/rcc/conda"
	"github.com/joshyorko/rcc/hamlet"
)

func TestCanParseDependencies(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	must_be.Nil(conda.AsDependency(""))
	wont_be.Nil(conda.AsDependency("python"))
	must_be.Equal("python", conda.AsDependency("python").Name)
	must_be.Equal("", conda.AsDependency("python").Qualifier)
	must_be.Equal("", conda.AsDependency("python").Versions)
	wont_be.Nil(conda.AsDependency("python=3.9.13"))
	must_be.Equal("python=3.7.4", conda.AsDependency("python=3.7.4").Original)
	must_be.Equal("python", conda.AsDependency("python=3.7.4").Name)
	must_be.Equal("=", conda.AsDependency("python=3.7.4").Qualifier)
	must_be.Equal("3.7.4", conda.AsDependency("python=3.7.4").Versions)
	must_be.Equal("1.8", conda.AsDependency("kamalia 1.8").Versions)
}

func TestCanCompareDependencies(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	first := conda.AsDependency("python")
	second := conda.AsDependency("python=3.7.7")
	third := conda.AsDependency("python=3.9.13")
	fourth := conda.AsDependency("robotframework=3.2")

	wont_be.True(first.IsExact())
	must_be.True(second.IsExact())

	must_be.True(first.SameAs(second))
	must_be.True(first.SameAs(third))
	wont_be.True(third.SameAs(fourth))

	chosen, err := first.ChooseSpecific(second)
	must_be.Nil(err)
	wont_be.Nil(chosen)
	must_be.Same(second, chosen)

	chosen, err = third.ChooseSpecific(first)
	must_be.Nil(err)
	wont_be.Nil(chosen)
	must_be.Same(third, chosen)

	chosen, err = first.ChooseSpecific(fourth)
	wont_be.Nil(err)
	must_be.Equal("Not same component: python vs. robotframework", err.Error())
	must_be.Nil(chosen)

	chosen, err = second.ChooseSpecific(third)
	wont_be.Nil(err)
	must_be.Equal("Wont choose between dependencies: python=3.7.7 vs. python=3.9.13", err.Error())
	must_be.Nil(chosen)
}

func TestCanCreateCondaYamlFromEmptyByteSlice(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := conda.CondaYamlFrom([]byte(""))
	must_be.Nil(err)
	wont_be.Nil(sut)
	must_be.Equal("", sut.Name)
	must_be.Equal("", sut.Prefix)
	must_be.Equal(0, len(sut.Channels))
	must_be.Equal(0, len(sut.Conda))
	must_be.Equal(0, len(sut.Pip))
	must_be.Equal(0, len(sut.PostInstall))
}

func TestCanReadPackageCondaYaml(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := conda.ReadPackageCondaYaml("testdata/conda.yaml", false)
	must_be.Nil(err)
	wont_be.Nil(sut)
	must_be.Equal("", sut.Name)
	must_be.Equal("", sut.Prefix)
	must_be.Equal(2, len(sut.Channels))
	must_be.Equal(4, len(sut.Conda))
	must_be.Equal(1, len(sut.Pip))
}

func TestProviderPlanNormalizationAndCumulativeKeys(t *testing.T) {
	legacy, err := conda.ReadPackageCondaYaml("testdata/case_package/package.yaml", false)
	if err != nil {
		t.Fatal(err)
	}
	if legacy.ProviderPlan != nil {
		t.Fatal("legacy package unexpectedly has provider plan")
	}
	plan, err := conda.ReadPackageCondaYamlFromContents([]byte("rcc:\n  schema-version: 1\n  layers:\n    - provider: rattler\n      version: 0.1.0\n      channels: [conda-forge]\n      packages: [python=3.12]\n    - provider: uv\n      version: 0.9.26\n      packages: [demo==1.0]\ndependencies: rcc-provider-plan-v1\n"), "package.yaml", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.ProviderPlan.Layers) != 2 || plan.ProviderPlan.Layers[1].Provider != "uv" {
		t.Fatalf("unexpected plan: %#v", plan.ProviderPlan)
	}
	keys, err := plan.ProviderLayerKeys()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || keys[0] == keys[1] {
		t.Fatalf("keys are not cumulative: %#v", keys)
	}
	changed := *plan
	changed.ProviderPlan = &conda.ProviderPlan{Layers: append([]conda.ProviderLayer(nil), plan.ProviderPlan.Layers...)}
	changed.ProviderPlan.Layers[0].Provider = "micromamba"
	changedKeys, err := changed.ProviderLayerKeys()
	if err != nil {
		t.Fatal(err)
	}
	if keys[0] == changedKeys[0] || keys[1] == changedKeys[1] {
		t.Fatalf("provider identity did not affect keys: %#v %#v", keys, changedKeys)
	}
}

func TestProviderIdentityChangesFromFirstAffectedLayer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		first  int
		change func(*conda.ProviderLayer)
	}{
		{"engine version", 0, func(l *conda.ProviderLayer) { l.Version = "2.10.1" }},
		{"helper digest", 0, func(l *conda.ProviderLayer) { l.NativeToolPin.SHA256 = strings.Repeat("b", 64) }},
		{"channel", 0, func(l *conda.ProviderLayer) { l.Channels = []string{"other"} }},
		{"index policy", 1, func(l *conda.ProviderLayer) { l.Policy = "different" }},
		{"task package", 1, func(l *conda.ProviderLayer) { l.Packages = []string{"other==1"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := conda.Environment{ProviderPlan: &conda.ProviderPlan{Layers: []conda.ProviderLayer{
				{Provider: "micromamba", Version: "2.10.0", Channels: []string{"local"}, NativeToolPin: &conda.NativeToolPin{Version: "2.10.0", SHA256: strings.Repeat("a", 64)}},
				{Provider: "pip", Version: "25.0.1", Packages: []string{"demo==1"}},
			}}}
			before, err := env.ProviderLayerKeys()
			if err != nil {
				t.Fatal(err)
			}
			original, err := env.AsYaml()
			if err != nil {
				t.Fatal(err)
			}
			tc.change(&env.ProviderPlan.Layers[tc.first])
			after, err := env.ProviderLayerKeys()
			if err != nil {
				t.Fatal(err)
			}
			updated, err := env.AsYaml()
			if err != nil || original == updated {
				t.Fatalf("full blueprint failed to distinguish change: %v", err)
			}
			for i := range before {
				if (before[i] == after[i]) != (i < tc.first) {
					t.Fatalf("unexpected cache identity at layer %d", i)
				}
			}
		})
	}
}

func TestProviderPlanRejectsUnsupportedSchemaAndMissingIdentity(t *testing.T) {
	if _, err := conda.ReadPackageCondaYamlFromContents([]byte("rcc:\n  schema-version: 2\n  layers: []\n"), "package.yaml", false); err == nil {
		t.Fatal("unsupported schema accepted")
	}
	if _, err := conda.ReadPackageCondaYamlFromContents([]byte("rcc: {schema-version: 1}"), "package.yaml", false); err == nil {
		t.Fatal("unguarded plan accepted")
	}
}

func TestCanReadPackageDevYaml(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := conda.ReadPackageCondaYaml("testdata/case_package_dev/package.yaml", true)
	must_be.Nil(err)
	wont_be.Nil(sut)
	must_be.Equal("", sut.Name)
	must_be.Equal("", sut.Prefix)
	must_be.Equal(3, len(sut.Conda))
	must_be.Equal(3, len(sut.Pip))
}

func TestCanReadPackageDevNotThereYaml(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := conda.ReadPackageCondaYaml("testdata/case_package/package.yaml", true)
	must_be.Nil(err)
	wont_be.Nil(sut)
	must_be.Equal("", sut.Name)
	must_be.Equal("", sut.Prefix)
	must_be.Equal(2, len(sut.Conda))
	must_be.Equal(2, len(sut.Pip))
}

func TestCanReadPackageNoDevYaml(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := conda.ReadPackageCondaYaml("testdata/case_package/package.yaml", false)
	must_be.Nil(err)
	wont_be.Nil(sut)
	must_be.Equal("", sut.Name)
	must_be.Equal("", sut.Prefix)
	must_be.Equal(2, len(sut.Conda))
	must_be.Equal(2, len(sut.Pip))
}

func TestCanMergeTwoEnvironments(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	left, err := conda.ReadPackageCondaYaml("testdata/third.yaml", false)
	must_be.Nil(err)
	wont_be.Nil(left)
	right, err := conda.ReadPackageCondaYaml("testdata/other.yaml", false)
	must_be.Nil(err)
	wont_be.Nil(right)
	sut, err := left.Merge(right)
	must_be.Nil(err)
	wont_be.Nil(sut)
	must_be.Equal("", sut.Name)
	must_be.Equal(2, len(sut.Channels))
	must_be.Equal(4, len(sut.Conda))
	must_be.Equal(1, len(sut.Pip))
	content, err := sut.AsYaml()
	must_be.Nil(err)
	must_be.True(len(content) > 100)
	pure, err := sut.AsPureConda().AsYaml()
	must_be.Nil(err)
	must_be.True(len(pure) > 100)
	must_be.True(len(content) > len(pure))
}

func TestCanCreateEmptyEnvironment(t *testing.T) {
	_, wont_be := hamlet.Specifications(t)

	sut := conda.SummonEnvironment("tmp/missing.yaml", false)
	wont_be.Nil(sut)
}

func TestCanGetLayersFromCondaYaml(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	sut, err := conda.ReadPackageCondaYaml("testdata/layers.yaml", false)
	must_be.Nil(err)
	wont_be.Nil(sut)

	layers := sut.AsLayers()
	wont_be.Nil(layers)
	wont_be.Equal(len(layers[0]), 0)
	must_be.True(len(layers[0]) < len(layers[1]))
	must_be.True(len(layers[1]) < len(layers[2]))
	wont_be.Equal(layers[0], layers[1])
	wont_be.Equal(layers[0], layers[2])
	wont_be.Equal(layers[1], layers[2])

	must_be.Equal("0d8cc85130420984", common.BlueprintHash([]byte(layers[0])))
	must_be.Equal("5be3e197c8c2c67d", common.BlueprintHash([]byte(layers[1])))
	must_be.Equal("d310697aca0840a1", common.BlueprintHash([]byte(layers[2])))

	fingerprints := sut.FingerprintLayers()
	must_be.Equal("0d8cc85130420984", fingerprints[0])
	must_be.Equal("5be3e197c8c2c67d", fingerprints[1])
	must_be.Equal("d310697aca0840a1", fingerprints[2])
}

func TestLegacyUvTargetBindingInvalidatesOnlyAffectedCacheLayers(t *testing.T) {
	legacy, err := conda.CondaYamlFrom([]byte("channels:\n  - conda-forge\ndependencies:\n  - python=3.12\n  - uv=0.9.22\n  - pip:\n      - demo==1.0\n"))
	if err != nil {
		t.Fatal(err)
	}
	layers := legacy.AsLayers()
	marker := "RCC legacy uv target-python cache epoch: 1"
	if strings.Contains(layers[0], marker) {
		t.Fatalf("Conda layer cache was unnecessarily invalidated: %s", layers[0])
	}
	if !strings.Contains(layers[1], marker) || !strings.Contains(layers[2], marker) {
		t.Fatalf("legacy uv pip/final cache epochs missing: %#v", layers)
	}

	uvNative, err := conda.CondaYamlFrom([]byte("dependencies:\n  - python=3.12\n  - uv=0.9.22\n  - pip:\n      - demo==1.0\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !uvNative.IsUvNative() {
		t.Fatal("fixture should select uv-native mode")
	}
	for _, layer := range uvNative.AsLayers() {
		if strings.Contains(layer, marker) {
			t.Fatalf("uv-native cache key changed: %#v", uvNative.AsLayers())
		}
	}
}

func TestValidateUvNativeRejectsExtraDeps(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	valid, err := conda.CondaYamlFrom([]byte(`
dependencies:
  - python=3.10.15
  - uv=0.10.2
`))
	must_be.Nil(err)
	must_be.True(valid.IsUvNative())
	must_be.Nil(valid.ValidateUvNative())

	invalid, err := conda.CondaYamlFrom([]byte(`
dependencies:
  - python=3.10.15
  - uv=0.10.2
  - invoke=2.2.0
`))
	must_be.Nil(err)
	must_be.True(invalid.IsUvNative())
	err = invalid.ValidateUvNative()
	wont_be.Nil(err)
	must_be.True(len(err.Error()) > 0)
}

func TestCacheability(t *testing.T) {
	must_be, wont_be := hamlet.Specifications(t)

	// some are from https://peps.python.org/pep-0508/

	must_be.True(conda.IsCacheable("A.B-C_D"))
	must_be.True(conda.IsCacheable("simple"))
	must_be.True(conda.IsCacheable("simple space separated")) // by itself, ok
	must_be.True(conda.IsCacheable("simple-parts"))
	must_be.True(conda.IsCacheable("simple_parts"))
	must_be.True(conda.IsCacheable("1.2.3"))
	must_be.True(conda.IsCacheable("2023c"))
	must_be.True(conda.IsCacheable("2023.3"))
	must_be.True(conda.IsCacheable("0.1.0.post0"))
	must_be.True(conda.IsSpecialCacheable("--use-feature", "truststore"))

	wont_be.True(conda.IsCacheable("a,b"))
	wont_be.True(conda.IsCacheable("simple or not"))
	wont_be.True(conda.IsCacheable("simple and other"))
	wont_be.True(conda.IsCacheable("-simple"))
	wont_be.True(conda.IsCacheable(" -simple"))
	wont_be.True(conda.IsCacheable("-c constraints.txt"))
	wont_be.True(conda.IsCacheable("-r requirements.txt"))
	wont_be.True(conda.IsCacheable("simple*"))
	wont_be.True(conda.IsCacheable("3.5.*"))
	wont_be.True(conda.IsCacheable("name@http://foo.com"))
	wont_be.True(conda.IsCacheable("requests[security]"))
	wont_be.True(conda.IsCacheable("./downloads/numpy-1.9.2-cp34-none-win32.whl"))
	wont_be.True(conda.IsCacheable("urllib3 @ https://github.com/urllib3/urllib3/archive/refs/tags/1.26.8.zip"))
	wont_be.True(conda.IsCacheable("urllib3@https://github.com/urllib3/urllib3/archive/refs/tags/1.26.8.zip"))
	wont_be.True(conda.IsCacheable("https://github.com/urllib3/urllib3/archive/refs/tags/1.26.8.zip"))
}
