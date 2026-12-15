package conda

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/joshyorko/rcc/common"
)

func TestLockIdentityAndAdmission(t *testing.T) {
	layer := ProviderLayer{Provider: "rattler", Version: "0.1.0", Channels: []string{"local"}, Packages: []string{"probe=1"}}
	env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{layer}}}
	keys, err := env.ProviderLayerKeys()
	if err != nil {
		t.Fatal(err)
	}
	legacy := common.BlueprintHash([]byte(fmt.Sprintf("rcc-provider-plan-v1/%s/%s\n0:rattler:0.1.0@:[\"local\"]:[\"probe=1\"]:\"\":\"\"\n", runtime.GOOS, runtime.GOARCH)))
	if keys[0] != legacy {
		t.Fatalf("unlocked identity changed: %q != %q", keys[0], legacy)
	}
	_, intent, err := lockIntent(env)
	if err != nil {
		t.Fatal(err)
	}
	entry := func(target, doc string) targetLock {
		return targetLock{doc, lockDigest(lockFormat, intent, target, doc)}
	}
	lock := dependencyLock{lockFormat, intent, map[string]targetLock{"linux-64": entry("linux-64", "a")}}
	if err = lock.validate(intent); err != nil {
		t.Fatal(err)
	}
	if lock.validate("stale") == nil {
		t.Fatal("accepted stale manifest")
	}
	key := func() string {
		copyEnv := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{layer}}}
		selected := lock.Targets["linux-64"]
		active := admittedLock{intent, "locked-v1-" + selected.Digest, selected.Document}
		if err := active.bind(copyEnv); err != nil {
			t.Fatal(err)
		}
		k, err := copyEnv.ProviderLayerKeys()
		if err != nil {
			t.Fatal(err)
		}
		return k[0]
	}
	a := key()
	lock.Targets["osx-arm64"] = entry("osx-arm64", "b")
	if key() != a || a == legacy {
		t.Fatal("unrelated target or unlocked identity collision")
	}
	lock.Targets["linux-64"] = entry("linux-64", "c")
	if key() == a {
		t.Fatal("record change did not change identity")
	}
	lock.Targets["linux-64"] = entry("win-64", "c")
	if lock.validate(intent) == nil {
		t.Fatal("target substitution accepted")
	}
	env.PostInstall = []string{"unsafe"}
	if _, _, err = lockIntent(env); err == nil {
		t.Fatal("accepted post-install")
	}
	env.PostInstall = nil
	env.ProviderPlan.Layers = append(env.ProviderPlan.Layers, ProviderLayer{Provider: "uv"})
	if _, _, err = lockIntent(env); err == nil {
		t.Fatal("accepted mixed plan")
	}
}
