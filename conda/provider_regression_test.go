package conda

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNonPythonCondaNameDoesNotOwnPythonDistribution(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"conda-meta/runtime.json": `{"name":"runtime","files":["lib/libruntime.so","site/README"]}`,
		"lib/libruntime.so":       "native runtime",
		"site/README":             "runtime installation notes",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	roots := map[string]bool{"site": true}
	before, err := snapshotProviderFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkProviderCollisions(root, []string{"runtime==1"}, before, roots); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "site", "runtime-1.dist-info")
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "METADATA"), []byte("Name: runtime\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyProviderOwnership(root, before, roots); err != nil {
		t.Fatal(err)
	}
	for _, protected := range []string{"conda-meta/runtime.json", "lib/libruntime.so", "site/README"} {
		path := filepath.Join(root, protected)
		original, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("overwritten"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := verifyProviderOwnership(root, before, roots); err == nil || !strings.Contains(err.Error(), protected) {
			t.Fatalf("unprotected native path %s: %v", protected, err)
		}
		if err := os.WriteFile(path, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestActivationPathsFollowConsumerPrefix(t *testing.T) {
	prefix := t.TempDir()
	data := `{"CONDA_PREFIX":"/producer/space","CERT_FILE":"/producer/space/certs/provider.pem","CUSTOM_PATH":"/producer/space/lib:/producer/space/other","UNRELATED":"/producer/space-other","MARKER":"ready"}`
	if err := os.WriteFile(filepath.Join(prefix, activateFile), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, entry := range LoadActivationEnvironment(prefix) {
		k, v, _ := strings.Cut(entry, "=")
		env[k] = v
	}
	if env["CERT_FILE"] != prefix+"/certs/provider.pem" || env["CUSTOM_PATH"] != prefix+"/lib:"+prefix+"/other" {
		t.Fatalf("producer-owned paths survived: %v", env)
	}
	if env["UNRELATED"] != "/producer/space-other" || env["MARKER"] != "ready" {
		t.Fatalf("unrelated value changed: %v", env)
	}
	winURI := rebaseActivationEnvironmentValue(`file:///C:/Producer/Space/wheels;file:///c:/producer/space/share`, `C:\Producer\Space`, `D:\Consumer\Space`)
	if winURI != `file:///D:/Consumer/Space/wheels;file:///D:/Consumer/Space/share` {
		t.Fatalf("Windows file URI did not rebase: %q", winURI)
	}
	macAlias := rebaseActivationEnvironmentValue(`/private/var/folders/producer/space/lib`, `/var/folders/producer/space`, `/consumer/space`)
	if macAlias != `/consumer/space/lib` {
		t.Fatalf("macOS /private alias did not rebase: %q", macAlias)
	}
}

func TestProviderRepeatedRequirements(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		packages  []string
		wantError bool
	}{
		{[]string{"repeat==1", "repeat==1"}, false},
		{[]string{"repeat==1", "repeat==2"}, false},
	} {
		err := checkTestProviderCollision(t, root, tc.packages)
		if (err != nil) != tc.wantError {
			t.Errorf("%v: %v", tc.packages, err)
		}
	}
}

func TestActivationCaptureBaselineDoesNotReplayPreviousDiff(t *testing.T) {
	prefix := t.TempDir()
	key := "RCC_TEST_CAPTURE_MARKER"
	t.Setenv(key, "")
	if err := os.WriteFile(filepath.Join(prefix, activateFile), []byte(`{"RCC_TEST_CAPTURE_MARKER":"required"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, activation := range []bool{false, true} {
		values := map[string]string{}
		for _, entry := range condaExecutionEnvironment(prefix, nil, false, activation) {
			key, value, _ := strings.Cut(entry, "=")
			values[key] = value
		}
		if (values[key] == "required") != activation {
			t.Fatalf("capture replay=%v: %v", activation, values)
		}
	}
}

func TestUVRuntimeActivationRequiresNativePrefix(t *testing.T) {
	if err := activateProviderEnvironment(io.Discard, t.TempDir(), ProviderLayer{Provider: "uv-runtime"}); err == nil {
		t.Fatal("accepted missing managed prefix")
	}
	for _, marker := range []string{"pyvenv.cfg", ".rcc_uv_prefix"} {
		prefix := t.TempDir()
		if err := os.WriteFile(filepath.Join(prefix, marker), nil, 0600); err != nil {
			t.Fatal(err)
		}
		script, err := createScriptWithMicromamba(prefix, "must-not-run-micromamba")
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(script)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "must-not-run-micromamba") {
			t.Fatalf("managed prefix invoked Conda activation: %s", content)
		}
	}
}

func TestRebaseActivationValueHandlesFlagsURIsAndContiguousMatches(t *testing.T) {
	for _, tc := range []struct {
		name, value, source, target, want string
	}{
		{"nested duplicate", "/opt/env/opt/env/bin", "/opt/env", "/new/home", "/new/home/opt/env/bin"},
		{"non-delimited contiguous", "foo/a/b/a/b", "/a/b", "/new/home", "foo/a/b/a/b"},
		{"similarly named prefix", "/p/env-other/lib", "/p/env", "/c/env", "/p/env-other/lib"},
		{"comma list", "/p/env/a,/p/env/b", "/p/env", "/c/env", "/c/env/a,/c/env/b"},
		{"compiler flags", "-Wl,-rpath,/p/env/lib -L/p/env/lib -I/p/env/include", "/p/env", "/c/env", "-Wl,-rpath,/c/env/lib -L/c/env/lib -I/c/env/include"},
		{"file URI", "file:///p/env/wheels", "/p/env", "/c/env", "file:///c/env/wheels"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := rebaseActivationValue(tc.value, tc.source, tc.target); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
