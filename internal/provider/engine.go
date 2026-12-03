package provider

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

type EngineInfo struct {
	Name    string
	Version string
}

type EngineDetectionResult struct {
	Engine     *EngineInfo
	RawVersion string
	Source     string
	Notices    []string
}

// normalizeNodeVersion returns a Node.js version as the provider sends it:
// trimmed and without a leading "v". Checkly resolves the result or refuses
// it. The provider does not validate it.
func normalizeNodeVersion(raw string) string {
	return strings.TrimPrefix(strings.TrimSpace(raw), "v")
}

func isVersionManagerAlias(value string) bool {
	return strings.HasPrefix(value, "lts/") || value == "lts" || value == "node" || value == "stable" || value == "latest"
}

// versionFileNodeValue returns the Node.js value of a version file. A
// version-manager alias such as "lts/*" is skipped. Detection then falls
// through to the next source.
func versionFileNodeValue(raw string) string {
	value := strings.TrimSpace(raw)
	if isVersionManagerAlias(value) {
		return ""
	}
	return value
}

func parseToolVersionsFile(content []byte) (nodeVersion string, bunVersion string) {
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		switch parts[0] {
		case "nodejs":
			if nodeVersion == "" {
				nodeVersion = parts[1]
			}
		case "bun":
			if bunVersion == "" {
				bunVersion = strings.TrimPrefix(parts[1], "v")
			}
		}
	}
	return nodeVersion, bunVersion
}

func parseBunVersionFile(content []byte) string {
	s := strings.TrimSpace(string(content))
	s = strings.TrimPrefix(s, "v")
	return s
}

// packageJSONEngineFields holds the engine fields of the root package.json.
// A field that is absent or not a string is empty.
type packageJSONEngineFields struct {
	DevEnginesRuntime string
	EnginesRuntime    string
	VoltaNode         string
	EnginesNode       string
	EnginesBun        string
}

func parsePackageJSONEngineFields(content []byte) packageJSONEngineFields {
	var pkg map[string]any
	if err := json.Unmarshal(content, &pkg); err != nil {
		return packageJSONEngineFields{}
	}
	devEngines := jsonObjectField(pkg, "devEngines")
	engines := jsonObjectField(pkg, "engines")
	return packageJSONEngineFields{
		DevEnginesRuntime: runtimeNodeVersion(devEngines["runtime"]),
		EnginesRuntime:    runtimeNodeVersion(engines["runtime"]),
		// "volta.extends" is not followed. The code bundle archive holds
		// just the check's own directory. An extends target normally points
		// at a workspace-root manifest outside it.
		VoltaNode:   jsonStringField(jsonObjectField(pkg, "volta"), "node"),
		EnginesNode: jsonStringField(engines, "node"),
		EnginesBun:  jsonStringField(engines, "bun"),
	}
}

func jsonObjectField(object map[string]any, key string) map[string]any {
	value, _ := object[key].(map[string]any)
	return value
}

func jsonStringField(object map[string]any, key string) string {
	value, _ := object[key].(string)
	return value
}

// runtimeNodeVersion returns the version of the first "node" entry whose
// version is a non-empty string in a devEngines.runtime or engines.runtime
// field. The field holds one entry or an array of them. An entry's onFail is
// ignored.
func runtimeNodeVersion(runtime any) string {
	entries, ok := runtime.([]any)
	if !ok {
		entries = []any{runtime}
	}
	for _, entry := range entries {
		object, _ := entry.(map[string]any)
		if jsonStringField(object, "name") != "node" {
			continue
		}
		if version := jsonStringField(object, "version"); strings.TrimSpace(version) != "" {
			return version
		}
	}
	return ""
}

func resolveBunVersion(raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.SplitN(raw, ".", 3)
	if len(parts) < 2 {
		// A bare major is read as its .0 minor so that it goes through the
		// rules instead of matching an alias such as bun "1"; detection only
		// ever pins a minor.
		return parts[0] + ".0"
	}
	return fmt.Sprintf("%s.%s", parts[0], parts[1])
}

var firstVersionRegex = regexp.MustCompile(`\d+(\.\d+)*`)

// extractVersionFromConstraint extracts the first version-like string from a
// semver constraint (e.g., ">=22" → "22", "^1.3" → "1.3").
func extractVersionFromConstraint(constraint string) string {
	m := firstVersionRegex.FindString(constraint)
	return m
}

// resolveBunRawVersion resolves a raw Bun version through the Bun rules.
// Returns the resolved version (or empty if denied/unparseable) and any notices.
func resolveBunRawVersion(rawVersion string) (string, []string) {
	version := resolveBunVersion(rawVersion)
	if version == "" {
		return "", nil
	}

	res := resolveEngineVersion(version, engineConfigs["bun"])
	if res.Denied {
		return "", res.Notices
	}
	return res.Version, res.Notices
}

// resolveBunConstraint resolves a semver constraint (from package.json
// engines.bun) through the Bun rules. Extracts the base version, then applies
// rules.
func resolveBunConstraint(constraint string) (string, []string) {
	// Try semver.minVersion first for accurate resolution
	c, err := semver.NewConstraint(constraint)
	if err == nil {
		// Test versions from the rules' targets to find the best match
		var best string
		var bestVer *semver.Version
		targets := collectTargets(engineConfigs["bun"])
		for _, t := range targets {
			sv, err := semver.NewVersion(t)
			if err != nil {
				continue
			}
			if c.Check(sv) {
				if bestVer == nil || sv.GreaterThan(bestVer) {
					best = t
					bestVer = sv
				}
			}
		}
		if best != "" {
			return resolveBunRawVersion(best)
		}
	}

	// Fallback: extract first version-like string from constraint
	extracted := extractVersionFromConstraint(constraint)
	if extracted == "" {
		return "", nil
	}
	return resolveBunRawVersion(extracted)
}

// collectTargets returns all unique target versions from the rules (plus default).
func collectTargets(config engineVersionConfig) []string {
	seen := make(map[string]bool)
	var targets []string
	if config.Default != "" {
		seen[config.Default] = true
		targets = append(targets, config.Default)
	}
	for _, r := range config.Rules {
		if r.Target != "" && !seen[r.Target] {
			seen[r.Target] = true
			targets = append(targets, r.Target)
		}
	}
	return targets
}

// detectNode returns the Node.js version of the first source that holds one,
// as the provider sends it, and the name of that source. Both are empty when
// no source holds one.
func detectNode(files map[string][]byte, pkg packageJSONEngineFields, toolVersionsNode string) (version string, source string) {
	sources := []struct {
		value  string
		source string
	}{
		{pkg.DevEnginesRuntime, "package.json devEngines.runtime"},
		{pkg.EnginesRuntime, "package.json engines.runtime"},
		{versionFileNodeValue(string(files[".node-version"])), ".node-version"},
		{versionFileNodeValue(string(files[".nvmrc"])), ".nvmrc"},
		{versionFileNodeValue(toolVersionsNode), ".tool-versions"},
		{pkg.VoltaNode, "package.json volta.node"},
		{pkg.EnginesNode, "package.json engines.node"},
	}
	for _, s := range sources {
		if version := normalizeNodeVersion(s.value); version != "" {
			return version, s.source
		}
	}
	return "", ""
}

func detectEngine(files map[string][]byte, packageManager string) *EngineDetectionResult {
	preferBun := packageManager == "bun"

	type candidate struct {
		engine     string
		version    string
		rawVersion string
		source     string
		notices    []string
	}

	var nodeCandidate, bunCandidate *candidate

	tryBun := func(raw, source string) {
		if bunCandidate != nil {
			return
		}
		resolved, notices := resolveBunRawVersion(raw)
		bunCandidate = &candidate{engine: "bun", version: resolved, rawVersion: raw, source: source, notices: notices}
	}

	var pkg packageJSONEngineFields
	if raw, ok := files["package.json"]; ok {
		pkg = parsePackageJSONEngineFields(raw)
	}

	tvNodeVersion, tvBunVersion := parseToolVersionsFile(files[".tool-versions"])

	if version, source := detectNode(files, pkg, tvNodeVersion); version != "" {
		nodeCandidate = &candidate{engine: "node", version: version, rawVersion: version, source: source}
	}

	// 1. .tool-versions (pinning file)
	if tvBunVersion != "" {
		tryBun(tvBunVersion, ".tool-versions")
	}

	// 2. .bun-version (pinning file)
	if bunCandidate == nil {
		if raw, ok := files[".bun-version"]; ok {
			if parsed := parseBunVersionFile(raw); parsed != "" {
				tryBun(parsed, ".bun-version")
			}
		}
	}

	// 3. package.json engines.bun (range, only consulted when no pinning
	// file was found)
	if bunCandidate == nil && pkg.EnginesBun != "" {
		if resolved, notices := resolveBunConstraint(pkg.EnginesBun); resolved != "" {
			bunCandidate = &candidate{engine: "bun", version: resolved, rawVersion: pkg.EnginesBun, source: "package.json engines.bun", notices: notices}
		}
	}

	toResult := func(c *candidate) *EngineDetectionResult {
		return &EngineDetectionResult{
			Engine:     &EngineInfo{Name: c.engine, Version: c.version},
			RawVersion: c.rawVersion,
			Source:     c.source,
			Notices:    c.notices,
		}
	}

	if preferBun {
		if bunCandidate != nil {
			return toResult(bunCandidate)
		}
		if nodeCandidate != nil {
			return toResult(nodeCandidate)
		}
	} else {
		if nodeCandidate != nil {
			return toResult(nodeCandidate)
		}
		if bunCandidate != nil {
			return toResult(bunCandidate)
		}
	}

	return nil
}
