package conda

import "testing"

func TestUnlockedUVInstallerKeepsRecordedResolutionPolicy(t *testing.T) {
	// v18.20.0 recorded the embedded default's digest for every unlocked uv
	// installer. The exact staged version is separately included in the layer key.
	layer := ProviderLayer{Provider: "uv", Version: defaultProviderPin("uv")}
	recorded, err := providerResolutionIdentity(layer)
	if err != nil {
		t.Fatal(err)
	}
	layer.Version = "0.13.13"
	policy, err := providerResolutionIdentity(layer)
	if err != nil {
		t.Fatal(err)
	}
	if policy != recorded {
		t.Fatalf("staged uv policy %q differs from recorded policy %q", policy, recorded)
	}
}
