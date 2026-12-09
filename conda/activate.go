package conda

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/joshyorko/rcc/common"
	"github.com/joshyorko/rcc/pathlib"
	"github.com/joshyorko/rcc/shell"
)

const (
	preformatMarker = "```"
	activateFile    = "rcc_activate.json"
)

func capturePreformatted(incoming string) ([]string, string) {
	lines := strings.SplitAfter(incoming, "\n")
	capture := false
	result := make([]string, 0, 5)
	pending := make([]string, 0, len(lines))
	other := make([]string, 0, len(lines))
	for _, line := range lines {
		flat := strings.TrimSpace(line)
		if strings.HasPrefix(flat, preformatMarker) {
			if len(pending) > 0 {
				result = append(result, strings.Join(pending, ""))
				pending = make([]string, 0, len(lines))
			}
			capture = !capture
			continue
		}
		if !capture {
			other = append(other, line)
			continue
		}
		pending = append(pending, line)
	}
	if len(pending) > 0 {
		result = append(result, strings.Join(pending, ""))
	}
	return result, strings.Join(other, "")
}

func createScript(targetFolder string) (string, error) {
	return createScriptWithMicromamba(targetFolder, BinMicromamba())
}

func createScriptWithMicromamba(targetFolder, micromamba string) (string, error) {
	scriptTemplate := activateScript
	if pathlib.IsFile(filepath.Join(targetFolder, "pyvenv.cfg")) || pathlib.IsFile(filepath.Join(targetFolder, ".rcc_uv_prefix")) {
		scriptTemplate = uvNativeActivateScript
	}

	script := template.New("script")
	script, err := script.Parse(scriptTemplate)
	if err != nil {
		return "", err
	}
	details := make(map[string]string)
	details["Rcc"] = common.BinRcc()
	details["Robocorphome"] = common.Product.Home()
	details["MambaRootPrefix"] = common.MambaRootPrefix()
	details["Micromamba"] = micromamba
	details["Live"] = targetFolder
	buffer := bytes.NewBuffer(nil)
	script.Execute(buffer, details)

	scriptfile := filepath.Join(targetFolder, fmt.Sprintf("rcc_activate%s", commandSuffix))
	err = pathlib.WriteFile(scriptfile, buffer.Bytes(), 0o755)
	if err != nil {
		return "", err
	}
	return scriptfile, nil
}

func parseJson(content string) (map[string]string, error) {
	result := make(map[string]string)
	err := json.Unmarshal([]byte(content), &result)
	return result, err
}

func diffStringMaps(before, after map[string]string) map[string]string {
	result := make(map[string]string)
	for key := range before {
		_, ok := after[key]
		if !ok {
			result[key] = ""
		}
	}
	for key, past := range before {
		future, ok := after[key]
		if ok && past != future {
			result[key] = future
		}
	}
	for key, value := range after {
		_, ok := before[key]
		if !ok {
			result[key] = value
		}
	}
	return result
}

func Activate(sink io.Writer, targetFolder string) error {
	return activateWithMicromamba(sink, targetFolder, BinMicromamba())
}

func activateWithMicromamba(sink io.Writer, targetFolder, micromamba string) error {
	environment := condaExecutionEnvironmentWithoutActivation(targetFolder)
	capture := func(command ...string) (string, int, error) {
		return shell.New(environment, ".", command...).CaptureOutput()
	}
	envCommand := []string{common.BinRcc(), "internal", "env", "--label", "before"}
	out, _, err := capture(envCommand...)
	if err != nil {
		return err
	}
	parts, _ := capturePreformatted(out)
	if len(parts) == 0 {
		return fmt.Errorf("Could not detect environment details from 'before' output.")
	}
	before, err := parseJson(parts[0])
	if err != nil {
		return err
	}

	script, err := createScriptWithMicromamba(targetFolder, micromamba)
	if err != nil {
		return err
	}

	out, _, err = capture(script)
	if err != nil {
		fmt.Fprintf(sink, "%v\n%s\n", err, out)
		return err
	}
	parts, other := capturePreformatted(out)
	fmt.Fprintf(sink, "%s\n", other)
	if len(parts) == 0 {
		return fmt.Errorf("Could not detect environment details from 'after' output.")
	}
	after, err := parseJson(parts[0])
	if err != nil {
		return err
	}
	difference := diffStringMaps(before, after)
	difference["CONDA_PREFIX"] = targetFolder
	body, err := json.MarshalIndent(difference, "", "  ")
	if err != nil {
		return err
	}
	targetJson := filepath.Join(targetFolder, activateFile)
	err = pathlib.WriteFile(targetJson, body, 0o644)
	if err != nil {
		return err
	}
	return nil
}

func LoadActivationEnvironment(targetFolder string) []string {
	result := []string{}
	targetJson := filepath.Join(targetFolder, activateFile)
	content, err := os.ReadFile(targetJson)
	if err != nil {
		return result
	}
	var entries map[string]string
	err = json.Unmarshal(content, &entries)
	if err != nil {
		return result
	}
	source := entries["CONDA_PREFIX"]
	if source == "" {
		source = entries["VIRTUAL_ENV"]
	}
	for name, value := range entries {
		if source != "" && source != targetFolder {
			value = rebaseActivationEnvironmentValue(value, source, targetFolder)
		}
		result = append(result, fmt.Sprintf("%s=%s", name, value))
	}
	common.Trace("Environment activation added %d variables.", len(result))
	return result
}

func rebaseActivationEnvironmentValue(value, source, target string) string {
	windows := strings.Contains(source, "\\")
	value = rebaseActivationValueWithCase(value, source, target, windows)
	if windows {
		value = rebaseActivationValueWithCase(value, strings.ReplaceAll(source, "\\", "/"), strings.ReplaceAll(target, "\\", "/"), true)
	}
	if strings.HasPrefix(source, "/var/") || strings.HasPrefix(source, "/tmp/") {
		value = rebaseActivationValueWithCase(value, "/private"+source, target, false)
	} else if strings.HasPrefix(source, "/private/var/") || strings.HasPrefix(source, "/private/tmp/") {
		value = rebaseActivationValueWithCase(value, strings.TrimPrefix(source, "/private"), target, false)
	}
	return value
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

func rebaseActivationValue(value, source, target string) string {
	return rebaseActivationValueWithCase(value, source, target, false)
}

func rebaseActivationValueWithCase(value, source, target string, caseInsensitive bool) string {
	if source == "" || source == target {
		return value
	}
	haystack, needle := value, source
	if caseInsensitive {
		haystack, needle = asciiLower(value), asciiLower(source)
	}
	var result strings.Builder
	pos := 0
	for {
		offset := strings.Index(haystack[pos:], needle)
		if offset < 0 {
			result.WriteString(value[pos:])
			return result.String()
		}
		at := pos + offset
		end := at + len(source)
		before := at == 0 || strings.ContainsRune("=;:\t\r\n \"',", rune(value[at-1]))
		if !before && at >= 2 && value[at-2] == '-' && isASCIIAlpha(value[at-1]) {
			before = at == 2 || strings.ContainsRune("=;:\t\r\n \"',", rune(value[at-3]))
		}
		if !before && at >= len("file://") && strings.EqualFold(value[at-len("file://"):at], "file://") {
			before = true
		}
		if !before && at >= len("file:///") && strings.EqualFold(value[at-len("file:///"):at], "file:///") {
			before = true
		}
		after := end == len(value) || strings.ContainsRune("/\\;:\t\r\n \"',", rune(value[end]))
		result.WriteString(value[pos:at])
		if before && after {
			result.WriteString(target)
		} else {
			result.WriteString(value[at:end])
		}
		pos = end
	}
}

func activateProviderEnvironment(output io.Writer, prefix string, owner ProviderLayer) error {
	if owner.Provider == "uv-runtime" {
		if !pathlib.IsFile(filepath.Join(prefix, "pyvenv.cfg")) && !pathlib.IsFile(filepath.Join(prefix, ".rcc_uv_prefix")) {
			return fmt.Errorf("uv-runtime activation requires a staged virtual environment")
		}
		return activateWithMicromamba(output, prefix, "")
	}
	binary, err := providerExecutable(owner)
	if err != nil {
		return err
	}
	if owner.Provider != "rattler" {
		return activateWithMicromamba(output, prefix, binary)
	}
	environment := condaExecutionEnvironmentWithoutActivation(prefix)
	out, _, err := shell.New(environment, ".", binary, "activate", prefix).CaptureOutput()
	if err != nil {
		return err
	}
	var values map[string]string
	if err := json.Unmarshal([]byte(out), &values); err != nil {
		return err
	}
	if values == nil {
		return fmt.Errorf("provider activation returned no environment object")
	}
	values["CONDA_PREFIX"] = prefix
	body, err := json.Marshal(values)
	if err != nil {
		return err
	}
	return pathlib.WriteFile(filepath.Join(prefix, activateFile), body, 0o644)
}
