package conda

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/joshyorko/rcc/cloud"
	"github.com/joshyorko/rcc/pathlib"
	"gopkg.in/yaml.v2"
)

type (
	packageDependencies struct {
		CondaForge []string `yaml:"conda-forge,omitempty"`
		Pypi       []string `yaml:"pypi,omitempty"`
	}
	internalPackage struct {
		Dependencies    *packageDependencies `yaml:"dependencies"`
		DevDependencies *packageDependencies `yaml:"dev-dependencies"`
		PostInstall     []string             `yaml:"post-install,omitempty"`
	}
)

func (it *internalPackage) AsEnvironment(devDependencies bool) (*Environment, error) {
	result := &Environment{
		Channels:    []string{"conda-forge"},
		PostInstall: []string{},
	}
	seenScripts := make(map[string]bool)
	result.PostInstall = addItem(seenScripts, it.PostInstall, result.PostInstall)
	if err := pushConda(result, it.condaDependencies(it.Dependencies)); err != nil {
		return nil, err
	}
	if err := pushPip(result, it.pipDependencies(it.Dependencies)); err != nil {
		return nil, err
	}
	if devDependencies {
		if err := pushConda(result, it.condaDependencies(it.DevDependencies)); err != nil {
			return nil, err
		}
		if err := pushPip(result, it.pipDependencies(it.DevDependencies)); err != nil {
			return nil, err
		}
	}
	if err := result.pipPromote(); err != nil {
		return nil, err
	}
	return result, nil
}

type providerPlanYaml struct {
	SchemaVersion int                 `yaml:"schema-version"`
	Layers        []ProviderLayerYaml `yaml:"layers"`
}

type ProviderLayerYaml struct {
	Policy        string         `yaml:"resolution-policy,omitempty"`
	ToolLock      *UVToolLock    `yaml:"tool-lock,omitempty"`
	NativeToolPin *NativeToolPin `yaml:"native-tool-pin,omitempty"`
	Provider      string         `yaml:"provider"`
	Version       string         `yaml:"version"`
	Channels      []string       `yaml:"channels,omitempty"`
	Packages      []string       `yaml:"packages,omitempty"`
}

func fixPipDependency(dependency *Dependency) *Dependency {
	if dependency != nil {
		if dependency.Qualifier == "=" {
			dependency.Original = fmt.Sprintf("%s==%s", dependency.Name, dependency.Versions)
			dependency.Qualifier = "=="
		}
	}
	return dependency
}

func (it *internalPackage) pipDependencies(useDependencies *packageDependencies) []*Dependency {
	if useDependencies != nil {
		result := make([]*Dependency, 0, len(useDependencies.Pypi))
		for _, item := range useDependencies.Pypi {
			dependency := AsDependency(item)
			if dependency != nil {
				result = append(result, fixPipDependency(dependency))
			}
		}
		return result
	} else {
		return []*Dependency{}
	}
}

func (it *internalPackage) condaDependencies(useDependencies *packageDependencies) []*Dependency {
	if useDependencies != nil {
		result := make([]*Dependency, 0, len(useDependencies.CondaForge))
		for _, item := range useDependencies.CondaForge {
			dependency := AsDependency(item)
			if dependency != nil {
				result = append(result, dependency)
			}
		}
		return result
	} else {
		return []*Dependency{}
	}
}

func packageYamlFrom(content []byte, devDependencies bool) (*Environment, error) {
	if env, handled, err := explicitProviderEnvironment(content, true, devDependencies); handled {
		return env, err
	}
	result := new(internalPackage)
	err := yaml.Unmarshal(content, result)
	if err != nil {
		return nil, err
	}
	return result.AsEnvironment(devDependencies)
}

func ReadPackageCondaYamlFromContents(content []byte, filename string, devDependencies bool) (*Environment, error) {
	basename := strings.ToLower(filepath.Base(filename))
	if basename == "package.yaml" {
		return packageYamlFrom(content, devDependencies)
	}
	if devDependencies {
		// error: only valid when dealing with a `package.yaml` file
		return nil, fmt.Errorf("'--devdeps' flag is only valid when dealing with a `package.yaml` file. Current file: %q", filename)
	}
	return CondaYamlFrom(content)
}

func ReadPackageCondaYaml(filename string, devDependencies bool) (*Environment, error) {
	var content []byte
	var err error

	if pathlib.IsFile(filename) {
		content, err = os.ReadFile(filename)
	} else {
		content, err = cloud.ReadFile(filename)
	}
	if err != nil {
		return nil, fmt.Errorf("%q: %w", filename, err)
	}

	return ReadPackageCondaYamlFromContents(content, filename, devDependencies)
}
