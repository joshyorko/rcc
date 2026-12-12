package conda

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"github.com/joshyorko/rcc/common"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestProviderPlanLayersRejectsUnknownProvider(t *testing.T) {
	env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "unknown", Version: "1"}}}}
	var output bytes.Buffer
	ok, fatal, _, _ := providerPlanLayers(env, t.TempDir(), &output, SkipNoLayers, nil, false)
	if ok || !fatal {
		t.Fatalf("expected explicit rejection, got ok=%v fatal=%v", ok, fatal)
	}
	if output.Len() == 0 {
		t.Fatal("expected a diagnostic")
	}
}

func TestProviderPlanLayersRejectsUnverifiedPartialRestore(t *testing.T) {
	env := &Environment{ProviderPlan: &ProviderPlan{Layers: []ProviderLayer{{Provider: "rattler", Version: "1"}}}}
	var output bytes.Buffer
	ok, fatal, _, _ := providerPlanLayers(env, t.TempDir(), &output, SkipMicromambaLayer, nil, false)
	if ok || !fatal {
		t.Fatalf("expected explicit rejection, got ok=%v fatal=%v", ok, fatal)
	}
}

// The owner interpreter itself can require activation, even for an isolated
// sysconfig probe. Exercise real verified helper and interpreter subprocesses.
func TestProviderOwnerActivationPrecedesPythonInventory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX helper fixture")
	}
	home := t.TempDir()
	previous := common.Product.Home()
	common.Product.ForceHome(home)
	t.Cleanup(func() { common.Product.ForceHome(previous) })
	t.Setenv("RCC_OWNER_RUNTIME", "")
	prefix := filepath.Join(home, "prefix")
	write := func(path, body string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(home, "channel", "channeldata.json"), "{}", 0600)
	write(filepath.Join(prefix, "site", "owner-1.dist-info", "METADATA"), "Name: Owner\n\n", 0600)
	wrapper := filepath.Join(home, "interpreter")
	write(wrapper, fmt.Sprintf(`#!/bin/sh
[ "$RCC_OWNER_RUNTIME" = ready ] || exit 19
[ "$1 $2 $3" = '-I -S -B' ] || exit 20
printf '%%s\n' '{"purelib":%q,"platlib":%q}'
`, filepath.Join(prefix, "site"), filepath.Join(prefix, "site")), 0755)
	helper := filepath.Join(home, "helper")
	body := fmt.Sprintf(`#!/bin/sh
case "$1" in
--version) printf '1.0.0\n';;
--protocol-version) printf '1\n';;
activate) printf '{"RCC_OWNER_RUNTIME":"ready"}\n';;
*) /bin/mkdir -p %q; /bin/cp %q %q;;
esac
`, filepath.Join(prefix, "bin"), wrapper, filepath.Join(prefix, "bin", "python"))
	write(helper, body, 0755)
	t.Setenv("RCC_RATTLER_SOURCE", helper)
	layer := ProviderLayer{Provider: "rattler", Version: "1.0.0", Channels: []string{"local"}, Packages: []string{"owner"}, NativeToolPin: &NativeToolPin{Version: "1.0.0", Target: common.Platform(), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(body))), Protocol: "1"}}
	if _, _, err := runProviderLayer(layer, 0, "owner", prefix, io.Discard, false); err != nil {
		t.Fatal(err)
	}
	inventory, err := os.ReadFile(filepath.Join(prefix, "rcc-provider-pypi-layer-0.json"))
	if err != nil || !strings.Contains(string(inventory), `"owner"`) {
		t.Fatalf("owner distribution inventory %q: %v", inventory, err)
	}
}
