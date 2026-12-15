package conda

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/joshyorko/rcc/common"
)

const lockFormat = "rcc-rattler-v1"
const maxLockBytes = 4 << 20

type targetLock struct {
	Document string `json:"rattler"`
	Digest   string `json:"sha256"`
}
type dependencyLock struct {
	Format  string                `json:"format"`
	Intent  string                `json:"intent"`
	Targets map[string]targetLock `json:"targets"`
}

func lockTarget(target string) bool {
	switch target {
	case "linux-64", "linux-aarch64", "osx-64", "osx-arm64", "win-64":
		return true
	}
	return false
}

func lockDigest(parts ...string) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// ReadLockManifest deliberately avoids unlocked resolution identity, which
// reads local repodata. Locked admission never needs a repository index.
func ReadLockManifest(path string) (*Environment, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	env, handled, err := parseExplicitProviderEnvironment(data, strings.EqualFold(filepath.Base(path), "package.yaml"), false, false)
	if err != nil {
		return nil, err
	}
	if !handled {
		return nil, errors.New("dependency lock requires a guarded provider plan")
	}
	for _, layer := range env.ProviderPlan.Layers {
		if layer.Policy != "" {
			return nil, errors.New("cannot lock an already materialized blueprint")
		}
	}
	return env, nil
}

func lockIntent(env *Environment) (ProviderLayer, string, error) {
	if env == nil || env.ProviderPlan == nil || len(env.ProviderPlan.Layers) != 1 || env.ProviderPlan.Layers[0].Provider != "rattler" || len(env.PostInstall) != 0 {
		return ProviderLayer{}, "", errors.New("dependency locking requires a single Rattler Conda layer without post-install")
	}
	layer := env.ProviderPlan.Layers[0]
	layer.Policy = ""
	data, err := json.Marshal(layer)
	if err != nil {
		return layer, "", err
	}
	policy, err := providerIdentity(layer, false)
	if err != nil {
		return layer, "", err
	}
	return layer, lockDigest(lockFormat, string(data), policy), nil
}

func (lock dependencyLock) validate(intent string) error {
	if lock.Format != lockFormat || lock.Intent != intent || len(lock.Targets) == 0 {
		return errors.New("stale or unsupported dependency lock")
	}
	for target, item := range lock.Targets {
		if !lockTarget(target) || item.Document == "" || item.Digest != lockDigest(lock.Format, intent, target, item.Document) {
			return errors.New("invalid dependency lock target or digest")
		}
	}
	return nil
}

func GenerateDependencyLock(env *Environment, targets []string, path string) error {
	layer, intent, err := lockIntent(env)
	if err != nil {
		return err
	}
	lock := dependencyLock{lockFormat, intent, map[string]targetLock{}}
	for _, target := range targets {
		if _, ok := lock.Targets[target]; ok || !lockTarget(target) {
			return fmt.Errorf("unsupported or duplicate target %q", target)
		}
		doc, err := invokeRattler("", layer, "resolve", target, "")
		if err != nil {
			return fmt.Errorf("resolve %s: %w", target, err)
		}
		lock.Targets[target] = targetLock{doc, lockDigest(lockFormat, intent, target, doc)}
	}
	if err := lock.validate(intent); err != nil {
		return err
	}
	body, err := json.MarshalIndent(lock, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	if len(body) > maxLockBytes {
		return errors.New("dependency lock too large")
	}
	out, err := os.CreateTemp(filepath.Dir(path), ".rcc-lock-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(out.Name()) }()
	_, writeErr := out.Write(body)
	if err = out.Close(); err != nil {
		return err
	}
	if writeErr != nil {
		return writeErr
	}
	return os.Rename(out.Name(), path)
}

// RCC runs one command per process. Pin the admitted bytes for every parse of
// the manifest and its canonical identity, including re-reads during staging.
type admittedLock struct{ intent, policy, document string }

var activeLock atomic.Pointer[admittedLock]

func UseDependencyLock(env *Environment, path string) (func(), error) {
	layer, intent, err := lockIntent(env)
	if err != nil {
		return nil, err
	}
	if common.WarrantyVoided() || common.RccRemoteOrigin() != "" || common.UnmanagedSpace {
		return nil, errors.New("locked mode requires managed local construction")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxLockBytes+1))
	if err != nil {
		return nil, err
	}
	var lock dependencyLock
	if len(data) > maxLockBytes || json.Unmarshal(data, &lock) != nil {
		return nil, errors.New("invalid dependency lock")
	}
	canonical, err := json.MarshalIndent(lock, "", "  ")
	if err != nil || !bytes.Equal(data, append(canonical, '\n')) {
		return nil, errors.New("noncanonical dependency lock")
	}
	if err = lock.validate(intent); err != nil {
		return nil, err
	}
	target := rattlerSubdir()
	item, ok := lock.Targets[target]
	if !ok || target != "linux-64" {
		return nil, errors.New("missing or unqualified native lock target")
	}
	if _, err = invokeRattler("", layer, "check", target, item.Document); err != nil {
		return nil, err
	}
	policy, err := providerIdentity(layer, false)
	if err != nil {
		return nil, err
	}
	admitted := &admittedLock{intent, "locked-v1-" + lockDigest(item.Digest, policy), item.Document}
	if !activeLock.CompareAndSwap(nil, admitted) {
		return nil, errors.New("dependency lock already active")
	}
	return func() { activeLock.CompareAndSwap(admitted, nil) }, nil
}

func (a *admittedLock) bind(env *Environment) error {
	_, intent, err := lockIntent(env)
	if err != nil {
		return err
	}
	layer := &env.ProviderPlan.Layers[0]
	if intent != a.intent || layer.Policy != "" && layer.Policy != a.policy {
		return errors.New("manifest differs from admitted dependency lock")
	}
	layer.Policy = a.policy
	return nil
}
