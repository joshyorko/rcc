package conda

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/joshyorko/rcc/blobs"
	"github.com/joshyorko/rcc/common"
	"github.com/joshyorko/rcc/settings"
)

// Set by the native candidate build after building the locked helper.
var rattlerHelperSHA256 string

func installRattlerLayer(prefix string, layer ProviderLayer) error {
	common.Log("Rattler disables Conda link scripts; use micromamba for packages that require them.")
	var action, document string
	if active := activeLock.Load(); active != nil {
		if layer.Policy != active.policy {
			return errors.New("locked provider policy mismatch")
		}
		action, document = "install", active.document
	}
	_, err := invokeRattler(prefix, layer, action, rattlerSubdir(), document)
	return err
}

func invokeRattler(prefix string, layer ProviderLayer, operation, platform, document string) (string, error) {
	verified, err := providerExecutable(layer)
	if err != nil {
		return "", err
	}
	channels, network, err := rattlerChannels(layer.Channels)
	if err != nil {
		return "", err
	}
	if platform == "" {
		return "", errors.New("unsupported Rattler platform")
	}
	private, err := os.MkdirTemp("", "rcc-rattler-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(private) }()
	cache := filepath.Join(common.Product.Home(), "rattler-cache")
	if err := os.MkdirAll(cache, 0o700); err != nil {
		return "", fmt.Errorf("create Rattler cache: %w", err)
	}
	body := map[string]interface{}{"protocol": 1, "prefix": prefix, "cache": cache, "platform": platform, "network": network, "channels": channels, "packages": layer.Packages}
	var args []string
	if operation != "" {
		args = []string{"dependency-lock"}
		body["protocol"] = 2
		body["operation"] = operation
		if document != "" {
			body["lock"] = document
		}
	}
	request, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, verified, args...)
	cmd.Dir = private
	cmd.Env = []string{"HOME=" + private, "TMPDIR=" + private, "TEMP=" + private, "TMP=" + private}
	if runtime.GOOS == "windows" {
		cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"))
	}
	cmd.Stdin = bytes.NewReader(request)
	diagnostic := &boundedRattlerOutput{}
	cmd.Stderr = diagnostic
	var result boundedLockDocument
	if operation == "resolve" {
		cmd.Stdout = &result
	}
	if err := cmd.Run(); err != nil {
		if operation != "" {
			return "", fmt.Errorf("rattler lock %s: %w (%s)", operation, err, rattlerDiagnostic(diagnostic.buf.String()))
		}
		return "", fmt.Errorf("rattler install: %w (%s)", err, rattlerDiagnostic(diagnostic.buf.String()))
	}
	if operation == "resolve" && (result.buf.Len() == 0 || result.buf.Len() > maxLockBytes) {
		return "", errors.New("invalid or oversized lock document")
	}
	return result.buf.String(), nil
}

type boundedLockDocument struct{ buf bytes.Buffer }

func (b *boundedLockDocument) Write(p []byte) (int, error) {
	if len(p) > maxLockBytes-b.buf.Len() {
		return 0, errors.New("lock document too large")
	}
	return b.buf.Write(p)
}

// Capture a bounded prefix without allowing helper output to exhaust memory.
type boundedRattlerOutput struct{ buf bytes.Buffer }

func (b *boundedRattlerOutput) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := 16384 - b.buf.Len(); remaining > 0 {
		if len(p) > remaining {
			p = p[:remaining]
		}
		_, _ = b.buf.Write(p)
	}
	return n, nil
}

// Do not forward arbitrary helper output: it may contain credentials or URLs.
func rattlerDiagnostic(output string) string {
	output = strings.ToLower(output)
	switch {
	case strings.Contains(output, "401"), strings.Contains(output, "403"), strings.Contains(output, "unauthorized"), strings.Contains(output, "authentication"):
		return "channel authentication or authorization failed"
	case strings.Contains(output, "certificate"), strings.Contains(output, "tls"), strings.Contains(output, "unknownissuer"):
		return "TLS or certificate failure"
	case strings.Contains(output, "solv"), strings.Contains(output, "unsatisfiable"):
		return "dependency resolution failed"
	default:
		return "helper failed; diagnostic details withheld"
	}
}

func embeddedTool(tool string) (string, error) {
	version, digest, size, ok := blobs.ProviderDefaultInfo(tool)
	if !ok {
		return "", fmt.Errorf("embedded %s default is unavailable in this build", tool)
	}
	path := filepath.Join(common.Product.Home(), "provider-tools", tool, version, common.Platform(), digest, nativeToolName(tool))
	if verifiedExecutable(path, digest, size) {
		return path, nil
	}
	stream, _, _, err := blobs.OpenProviderDefault(tool)
	if err != nil {
		return "", err
	}
	defer func() { _ = stream.Close() }()
	if err = publishExecutable(path, digest, size, stream); err != nil {
		return "", err
	}
	common.PlatformSyncDelay()
	return path, nil
}

func providerExecutable(layer ProviderLayer) (string, error) {
	if layer.NativeToolPin != nil {
		return ResolveNativeToolPin(common.Product.Home(), layer.Provider, *layer.NativeToolPin, os.Getenv("RCC_"+strings.ToUpper(layer.Provider)+"_SOURCE"))
	}
	if layer.Provider == "micromamba" {
		if MustMicromamba() {
			return BinMicromamba(), nil
		}
		return "", errors.New("micromamba unavailable")
	}
	if layer.Provider == "uv" || layer.Provider == "uv-runtime" {
		if layer.ToolLock != nil {
			return ResolveLockedUv(*layer.ToolLock)
		}
		if isEmbeddedProviderDefault("uv", layer.Version) {
			return embeddedTool("uv")
		}
		if MustUv(layer.Version) {
			return UvBinaryPath(layer.Version), nil
		}
		return "", fmt.Errorf("verified uv %s unavailable", layer.Version)
	}
	if _, _, _, ok := blobs.ProviderDefaultInfo("rattler"); ok {
		return embeddedTool("rattler")
	}
	// Development-only sidecar, authenticated with the hash set by the native build.
	digest, err := hex.DecodeString(rattlerHelperSHA256)
	if err != nil || len(digest) != 32 {
		return "", errors.New("this RCC build has no pinned native Rattler helper")
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	pin := NativeToolPin{Version: layer.Version, Target: common.Platform(), SHA256: rattlerHelperSHA256, Protocol: "1"}
	return ResolveNativeToolPin(common.Product.Home(), "rattler", pin, filepath.Join(filepath.Dir(exe), nativeToolName("rattler")))
}

type rattlerNetwork struct {
	HTTPS         bool   `json:"allow_https"`
	CABundle      string `json:"ca_bundle_pem,omitempty"`
	ProxyURL      string `json:"proxy_url,omitempty"`
	Authorization string `json:"authorization,omitempty"`
}

func rattlerChannels(names []string) ([]string, *rattlerNetwork, error) {
	if len(names) == 1 && names[0] == "local" {
		path, ok := LocalChannel()
		if !ok {
			return nil, nil, errors.New("RCC local channel is unavailable")
		}
		return []string{path}, nil, nil
	}
	if len(names) == 0 || !settings.Global.VerifySsl() || settings.Global.NoRevocation() || settings.Global.LegacyRenegotiation() || settings.Global.HasMicroMambaRc() {
		return nil, nil, errors.New("requested Rattler transport policy is unsupported")
	}
	policy := &rattlerNetwork{HTTPS: true}
	if settings.Global.HasCaBundle() {
		data, err := os.ReadFile(common.CaBundleFile())
		if err != nil {
			return nil, nil, err
		}
		policy.CABundle = string(data)
	}
	alias := settings.Global.CondaURL()
	if alias == "" {
		alias = settings.Global.CondaLink(".")
	}
	endpoint, err := url.Parse(alias)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, nil, errors.New("rattler requires an HTTPS channel alias")
	}
	if user := endpoint.User; user != nil {
		password, hasPassword := user.Password()
		if !hasPassword || user.Username() == "" || strings.Contains(user.Username(), ":") {
			return nil, nil, errors.New("rattler channel authentication requires an explicit HTTP Basic username and password")
		}
		policy.Authorization = "Basic " + base64.StdEncoding.EncodeToString([]byte(user.Username()+":"+password))
		endpoint.User = nil
	}
	if proxy := settings.ProfileProxyFor(endpoint); proxy != "" {
		u, err := url.Parse(proxy)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return nil, nil, errors.New("unsupported Rattler proxy URL")
		}
		policy.ProxyURL = proxy
	}
	channels := make([]string, 0, len(names))
	for _, name := range names {
		if name == "local" || !providerChannel.MatchString(name) {
			return nil, nil, errors.New("mixing local and remote Rattler channels is unsupported")
		}
		channels = append(channels, strings.TrimSuffix(endpoint.String(), "/")+"/"+name+"/")
	}
	return channels, policy, nil
}

func rattlerSubdir() string {
	return map[string]string{"linux_amd64": "linux-64", "linux_arm64": "linux-aarch64", "darwin_amd64": "osx-64", "darwin_arm64": "osx-arm64", "windows_amd64": "win-64"}[common.Platform()]
}
