package environmentartifact

import (
	"fmt"
	"gopkg.in/yaml.v2"
)

const LinuxNativeLibrarySearchV1 = "linux-native-library-search-v1"

// BlueprintFeatures binds optional execution semantics to Artifact admission.
// Older RCC readers reject this required feature rather than silently ignoring it.
func BlueprintFeatures(blueprint []byte) ([]string, error) {
	var spec struct {
		RCC struct {
			Libraries []string `yaml:"linux-native-libraries"`
		} `yaml:"rcc"`
	}
	if err := yaml.Unmarshal(blueprint, &spec); err != nil {
		return nil, fmt.Errorf("decode blueprint execution features: %w", err)
	}
	features := []string{}
	if len(spec.RCC.Libraries) > 0 {
		features = append(features, LinuxNativeLibrarySearchV1)
	}
	return features, nil
}
