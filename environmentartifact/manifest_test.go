package environmentartifact

import (
	"strings"
	"testing"
)

func testDigest(t *testing.T, digit string) Digest {
	t.Helper()
	digest, err := ParseDigest("sha256:" + strings.Repeat(digit, 64))
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

func testManifestInput(t *testing.T) ManifestInput {
	t.Helper()
	platform := Platform{OS: "linux", Arch: "amd64", RCCPlatform: "linux_amd64"}
	builder := Builder{Kind: "rcc-holotree-v12", RCCVersion: "v0.test", CompatibilityKey: "v12-gzip-sha256"}
	return ManifestInput{
		Specification: Specification{
			Descriptor: Descriptor{MediaType: SpecificationMediaType, Digest: testDigest(t, "a"), Size: 17},
			SourceKind: "robot.yaml",
			Platform:   platform,
			Builder:    builder,
		},
		LegacyBlueprint: LegacyBlueprint{
			Descriptor:         Descriptor{MediaType: LegacyBlueprintMediaType, Digest: testDigest(t, "b"), Size: 23},
			LegacyBlueprintKey: "0123456789abcdef",
		},
		Platform: platform,
		Builder:  builder,
		Catalogs: []CatalogDescriptor{{
			Descriptor: Descriptor{MediaType: CatalogV12MediaType, Digest: testDigest(t, "c"), Size: 31},
			LegacyName: "0123456789abcdefv12.linux_amd64",
		}},
		ObjectIndex: Descriptor{MediaType: ObjectIndexMediaType, Digest: testDigest(t, "d"), Size: 41},
		Requirements: Requirements{
			CatalogReader:                "v12",
			Encoding:                     "gzip",
			LegacyLogicalDigestAlgorithm: "sha256",
			RequiredFeatures:             []string{},
			Compatibility:                testCompatibilityRequirements(),
		},
	}
}

func TestManifestGoldenCanonicalBytesAndArtifactDigest(t *testing.T) {
	manifest, content, err := NewManifest(testManifestInput(t))
	if err != nil {
		t.Fatal(err)
	}

	wantDigest := "sha256:75a16040cf2807ad78150f6505be2fa2144ddd048926680033d150cb2be91747"
	if got := manifest.ArtifactDigest.String(); got != wantDigest {
		identity, identityErr := manifest.IdentityBytes()
		t.Fatalf("artifact digest = %q, want %q (identity %s, error %v)", got, wantDigest, identity, identityErr)
	}
	want := `{"mediaType":"application/vnd.rcc.environment.manifest.v1+json","schemaVersion":1,"artifactDigest":"sha256:75a16040cf2807ad78150f6505be2fa2144ddd048926680033d150cb2be91747","specification":{"mediaType":"application/vnd.rcc.environment.specification.v1+json","digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":17,"sourceKind":"robot.yaml","platform":{"os":"linux","arch":"amd64","rccPlatform":"linux_amd64"},"builder":{"kind":"rcc-holotree-v12","rccVersion":"v0.test","compatibilityKey":"v12-gzip-sha256"}},"legacyBlueprint":{"mediaType":"application/vnd.rcc.environment.legacy-blueprint.v1+yaml","digest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","size":23,"legacyBlueprintKey":"0123456789abcdef"},"platform":{"os":"linux","arch":"amd64","rccPlatform":"linux_amd64"},"builder":{"kind":"rcc-holotree-v12","rccVersion":"v0.test","compatibilityKey":"v12-gzip-sha256"},"catalogs":[{"mediaType":"application/vnd.rcc.holotree.catalog.v12+gzip","digest":"sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","size":31,"legacyName":"0123456789abcdefv12.linux_amd64"}],"objectIndex":{"mediaType":"application/vnd.rcc.environment.object-index.v1+json","digest":"sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","size":41},"requirements":{"catalogReader":"v12","encoding":"gzip","legacyLogicalDigestAlgorithm":"sha256","requiredFeatures":[],"compatibility":{"schemaVersion":1,"relocationVersion":"holotree-v12-path-rewrite-v1","python":{"implementation":"cpython","version":"3.11.9","abi":"cp311"},"os":{"family":"linux","minimumVersion":"6.6","kernelMinimum":"6.6","libc":"glibc","libcMinimum":"2.34","nativeArchitecture":"amd64","translationPolicy":"native-only","runtime":"","requiredLibraries":["libc.so.6"]},"cpu":{"architecture":"amd64","requiredFeatures":["sse2"]},"filesystem":{"caseSensitive":true,"symlinks":true,"junctions":false,"longPaths":true,"minimumMaxPath":260},"systemRequirementsOverridden":false}}}`
	if got := string(content); got != want {
		t.Fatalf("canonical manifest:\n%s\nwant:\n%s", got, want)
	}
}

func TestManifestDigestExcludesOnlySelfReference(t *testing.T) {
	base, _, err := NewManifest(testManifestInput(t))
	if err != nil {
		t.Fatal(err)
	}

	changed := testManifestInput(t)
	changed.Builder.RCCVersion = "v0.changed"
	changed.Specification.Builder.RCCVersion = "v0.changed"
	mutated, _, err := NewManifest(changed)
	if err != nil {
		t.Fatal(err)
	}
	if mutated.ArtifactDigest == base.ArtifactDigest {
		t.Fatal("identity-bearing builder change did not change artifact digest")
	}

	base.ArtifactDigest = testDigest(t, "f")
	identity, err := base.IdentityBytes()
	if err != nil {
		t.Fatal(err)
	}
	if got := DigestBytes(identity).String(); got != "sha256:75a16040cf2807ad78150f6505be2fa2144ddd048926680033d150cb2be91747" {
		t.Fatalf("identity projection included self-reference: %s", got)
	}
}

func TestManifestAcceptsReleasedPlatforms(t *testing.T) {
	for platform := range SupportedPlatforms {
		t.Run(platform.OS+"-"+platform.Arch, func(t *testing.T) {
			input := testManifestInput(t)
			input.Platform = platform
			input.Specification.Platform = platform
			input.Catalogs[0].LegacyName = "0123456789abcdefv12." + platform.RCCPlatform
			input.Requirements.Compatibility.OS.Family = platform.OS
			input.Requirements.Compatibility.OS.NativeArchitecture = platform.Arch
			input.Requirements.Compatibility.CPU.Architecture = platform.Arch
			if platform.OS != "linux" {
				input.Requirements.Compatibility.OS.LibC = ""
				input.Requirements.Compatibility.OS.LibCMinimum = ""
				input.Requirements.Compatibility.OS.RequiredLibraries = []string{}
			}
			if platform.Arch != "amd64" {
				input.Requirements.Compatibility.CPU.RequiredFeatures = []string{}
			}
			if _, _, err := NewManifest(input); err != nil {
				t.Fatalf("released platform rejected: %v", err)
			}
		})
	}
}

func TestManifestRejectsUnsupportedPlatform(t *testing.T) {
	input := testManifestInput(t)
	input.Platform = Platform{OS: "freebsd", Arch: "amd64", RCCPlatform: "freebsd_amd64"}
	input.Specification.Platform = input.Platform
	if _, _, err := NewManifest(input); err == nil {
		t.Fatal("unsupported platform accepted")
	}
}

func TestDecodeManifestRejectsUnknownDuplicateAndTrailingJSON(t *testing.T) {
	_, canonical, err := NewManifest(testManifestInput(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeManifest(canonical); err != nil {
		t.Fatalf("canonical manifest rejected: %v", err)
	}

	cases := map[string][]byte{
		"unknown":    []byte(`{"unknown":true}`),
		"duplicate":  []byte(`{"mediaType":"a","mediaType":"b"}`),
		"trailing":   append(append([]byte{}, canonical...), []byte(` {}`)...),
		"whitespace": append([]byte("\n"), canonical...),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeManifest(content); err == nil {
				t.Fatal("non-canonical manifest accepted")
			}
		})
	}
}

func TestSemanticSpecificationAndLegacyBlueprintAreDistinctDescriptors(t *testing.T) {
	input := testManifestInput(t)
	manifest, _, err := NewManifest(input)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Specification.Digest == manifest.LegacyBlueprint.Digest {
		t.Fatal("semantic specification and legacy blueprint identities were conflated")
	}
	if manifest.Specification.SourceKind != "robot.yaml" || manifest.LegacyBlueprint.LegacyBlueprintKey != "0123456789abcdef" {
		t.Fatal("descriptor-specific compatibility fields were lost")
	}
}

func TestManifestRejectsContradictorySpecificationMetadata(t *testing.T) {
	input := testManifestInput(t)
	input.Specification.Platform.Arch = "arm64"
	if _, _, err := NewManifest(input); err == nil {
		t.Fatal("specification platform contradicting manifest platform was accepted")
	}

	input = testManifestInput(t)
	input.Specification.Builder.RCCVersion = "v0.other"
	if _, _, err := NewManifest(input); err == nil {
		t.Fatal("specification builder contradicting manifest builder was accepted")
	}

	input = testManifestInput(t)
	input.Requirements.Compatibility.OS.NativeArchitecture = "arm64"
	input.Requirements.Compatibility.CPU.Architecture = "arm64"
	if _, _, err := NewManifest(input); err == nil {
		t.Fatal("compatibility architecture contradicting manifest platform was accepted")
	}
}

func TestManifestRejectsConflatedSpecificationAndLegacyBlueprintIdentity(t *testing.T) {
	input := testManifestInput(t)
	input.Specification.Descriptor = input.LegacyBlueprint.Descriptor
	input.Specification.MediaType = SpecificationMediaType
	if _, _, err := NewManifest(input); err == nil {
		t.Fatal("one digest was accepted as both semantic specification and legacy blueprint")
	}
}

func TestValidateSpecificationBytesRequiresCanonicalJSONObject(t *testing.T) {
	for name, content := range map[string][]byte{
		"legacy yaml": []byte("dependencies:\n  - python=3.11\n"),
		"whitespace":  []byte(" {\"dependencies\":[\"python=3.11\"]}"),
		"duplicate":   []byte(`{"dependencies":[],"dependencies":["python"]}`),
		"array":       []byte(`[]`),
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateSpecificationBytes(content); err == nil {
				t.Fatal("invalid semantic specification accepted")
			}
		})
	}
	if err := ValidateSpecificationBytes([]byte(`{"dependencies":["python=3.11"],"source":"robot.yaml"}`)); err != nil {
		t.Fatalf("canonical semantic specification rejected: %v", err)
	}
}

func TestManifestRejectsCatalogNameNotBoundToLegacyBlueprintKey(t *testing.T) {
	input := testManifestInput(t)
	input.Catalogs[0].LegacyName = "ffffffffffffffffv12.linux_amd64"
	if _, _, err := NewManifest(input); err == nil {
		t.Fatal("catalog name unrelated to legacy blueprint key accepted")
	}
}

func TestDecodeManifestRejectsNullRequiredFeatures(t *testing.T) {
	manifest, _, err := NewManifest(testManifestInput(t))
	if err != nil {
		t.Fatal(err)
	}
	manifest.Requirements.RequiredFeatures = nil
	identity, err := manifest.IdentityBytes()
	if err != nil {
		t.Fatal(err)
	}
	manifest.ArtifactDigest = DigestBytes(identity)
	content, err := manifest.CanonicalBytes()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeManifest(content); err == nil {
		t.Fatal("requiredFeatures:null accepted as a distinct no-feature identity")
	}
}

func TestManifestNativeLibraryFeatureAdmission(t *testing.T) {
	for _, features := range [][]string{{LinuxNativeLibrarySearchV1}, {"unknown-native-feature"}, {LinuxNativeLibrarySearchV1, LinuxNativeLibrarySearchV1}} {
		input := testManifestInput(t)
		input.Requirements.RequiredFeatures = features
		_, content, err := NewManifest(input)
		if len(features) == 1 && features[0] == LinuxNativeLibrarySearchV1 {
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeManifest(content); err != nil {
				t.Fatal(err)
			}
		} else if err == nil {
			t.Fatalf("accepted unsupported features: %v", features)
		}
	}
	for _, blueprint := range []struct {
		body string
		want int
	}{
		{"dependencies: [python]\n", 0},
		{"dependencies: rcc-provider-plan-v1\nrcc:\n  linux-native-libraries: [libdemo.so.1]\n", 1},
	} {
		features, err := BlueprintFeatures([]byte(blueprint.body))
		if err != nil || len(features) != blueprint.want {
			t.Fatalf("blueprint features %v %v", features, err)
		}
	}
}
