package conda

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/joshyorko/rcc/common"
)

func TestMustUvWarmReceiptOffline(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture is a POSIX executable")
	}
	previous := common.Product.Home()
	common.Product.ForceHome(t.TempDir())
	t.Cleanup(func() { common.Product.ForceHome(previous) })
	version := "9.8.7"
	binary := []byte("#!/bin/sh\necho uv 9.8.7\n")
	archive := filepath.Join(t.TempDir(), "fixture.tar.gz")
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err = tw.WriteHeader(&tar.Header{Name: "uv-" + uvPlatformTarget() + "/uv", Mode: 0755, Size: int64(len(binary))}); err != nil {
		t.Fatal(err)
	}
	if _, err = tw.Write(binary); err != nil {
		t.Fatal(err)
	}
	if err = tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	archiveHash, err := uvHash(archive)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binary)
	pin := UVToolLock{version, uvPlatformTarget(), archiveHash, hex.EncodeToString(sum[:])}
	if err = retainUVArchive(pin, archive); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(pin)
	if err != nil {
		t.Fatal(err)
	}
	if err = writeUvLock(UvBinaryPath(version)+".lock.json", body); err != nil {
		t.Fatal(err)
	}
	// A broken proxy makes accidental HTTP unusable; repeated calls must succeed.
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	for i := 0; i < 2; i++ {
		if !MustUv(version) {
			t.Fatal("warm offline receipt failed")
		}
		for _, provider := range []string{"uv-runtime", "uv"} {
			layer := ProviderLayer{Provider: provider, Version: version}
			path, err := providerExecutable(layer)
			if err != nil || path != UvBinaryPath(version) {
				t.Fatalf("portable %s pin did not use verified cache: %q, %v", provider, path, err)
			}
		}
		if _, err := selectedProviderUV(ProviderLayer{Provider: "uv", Version: version}, t.TempDir()); err != nil {
			t.Fatalf("UV install layer required an exposed task tool: %v", err)
		}
	}
	pin.BinarySHA256 = archiveHash
	body, _ = json.Marshal(pin)
	if err = writeUvLock(UvBinaryPath(version)+".lock.json", body); err != nil {
		t.Fatal(err)
	}
	if MustUv(version) {
		t.Fatal("corrupt receipt accepted")
	}
}
