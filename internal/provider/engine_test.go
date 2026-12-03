package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseToolVersionsFile(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		wantNode string
		wantBun  string
	}{
		{"nodejs entry", "nodejs 22.14.0", "22.14.0", ""},
		{"bun entry", "bun 1.3.11", "", "1.3.11"},
		{"multiple tools with nodejs", "python 3.12.0\nnodejs 24.1.0", "24.1.0", ""},
		{"comments and blanks", "# comment\n\nnodejs 22.14.0", "22.14.0", ""},
		{"both nodejs and bun", "nodejs 22.14.0\nbun 1.3.11", "22.14.0", "1.3.11"},
		{"no match", "python 3.12.0\nruby 3.3.0", "", ""},
		{"empty", "", "", ""},
		{"nodejs token as written", "nodejs v22.14.0", "v22.14.0", ""},
		{"bun without its v prefix", "bun v1.3.11", "", "1.3.11"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotNode, gotBun := parseToolVersionsFile([]byte(tt.content))
			if gotNode != tt.wantNode || gotBun != tt.wantBun {
				t.Errorf("parseToolVersionsFile(%q) = (%q, %q), want (%q, %q)",
					tt.content, gotNode, gotBun, tt.wantNode, tt.wantBun)
			}
		})
	}
}

func TestParseBunVersionFile(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{"full version", "1.3.11", "1.3.11"},
		{"major.minor", "1.3", "1.3"},
		{"with whitespace", "  1.3.11\n", "1.3.11"},
		{"with v prefix", "v1.3.11", "1.3.11"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseBunVersionFile([]byte(tt.content))
			if got != tt.want {
				t.Errorf("parseBunVersionFile(%q) = %q, want %q", tt.content, got, tt.want)
			}
		})
	}
}

func TestParsePackageJSONEngineFields(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    packageJSONEngineFields
	}{
		{"node engine", `{"engines":{"node":">=18"}}`, packageJSONEngineFields{EnginesNode: ">=18"}},
		{"bun engine", `{"engines":{"bun":">=1.0"}}`, packageJSONEngineFields{EnginesBun: ">=1.0"}},
		{"both", `{"engines":{"node":"^22","bun":">=1.3"}}`, packageJSONEngineFields{EnginesNode: "^22", EnginesBun: ">=1.3"}},
		{"volta pin", `{"volta":{"node":"24.17.0","pnpm":"10.30.0"}}`, packageJSONEngineFields{VoltaNode: "24.17.0"}},
		{"runtime fields", `{"devEngines":{"runtime":{"name":"node","version":"^24"}},"engines":{"runtime":[{"name":"node","version":">=22"}]}}`, packageJSONEngineFields{DevEnginesRuntime: "^24", EnginesRuntime: ">=22"}},
		{"non-string node values", `{"engines":{"node":22,"bun":">=1.3"},"volta":{"node":24}}`, packageJSONEngineFields{EnginesBun: ">=1.3"}},
		{"no engines", `{"name":"test"}`, packageJSONEngineFields{}},
		{"malformed json", `{invalid`, packageJSONEngineFields{}},
		{"empty", ``, packageJSONEngineFields{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parsePackageJSONEngineFields([]byte(tt.content)); got != tt.want {
				t.Errorf("parsePackageJSONEngineFields(%q) = %+v, want %+v", tt.content, got, tt.want)
			}
		})
	}
}

func TestResolveBunVersion(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"1.3.11", "1.3"},
		{"1.3", "1.3"},
		{"1", "1.0"},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := resolveBunVersion(tt.input)
			if got != tt.want {
				t.Errorf("resolveBunVersion(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestResolveEngineVersion(t *testing.T) {
	bunConfig := engineConfigs["bun"]

	tests := []struct {
		name        string
		version     string
		config      engineVersionConfig
		wantVersion string
		wantDenied  bool
		wantNotice  bool
	}{
		{"bun 1.3 allowed", "1.3", bunConfig, "1.3", false, false},
		{"bun 1.2 remapped to 1.3 with notice", "1.2", bunConfig, "1.3", false, true},
		{"bun 1.4 allowed", "1.4", bunConfig, "1.4", false, false},
		{"bun 1.4.4 resolves to 1.4", "1.4.4", bunConfig, "1.4", false, false},
		{"bun 1 (latest available) allowed", "1", bunConfig, "1", false, false},
		{"bun 1.5 remapped to 1.4 with notice", "1.5", bunConfig, "1.4", false, true},
		{"bun 1.10 remapped to 1.4 with notice", "1.10", bunConfig, "1.4", false, true},
		{"bun 2.0 denied", "2.0", bunConfig, "", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := resolveEngineVersion(tt.version, tt.config)
			if res.Denied != tt.wantDenied {
				t.Errorf("Denied = %v, want %v", res.Denied, tt.wantDenied)
			}
			if !tt.wantDenied && res.Version != tt.wantVersion {
				t.Errorf("Version = %q, want %q", res.Version, tt.wantVersion)
			}
			if tt.wantNotice && len(res.Notices) == 0 {
				t.Error("expected notice but got none")
			}
			if !tt.wantNotice && len(res.Notices) > 0 {
				t.Errorf("expected no notice but got %v", res.Notices)
			}
		})
	}
}

func TestDetectEngine(t *testing.T) {
	tests := []struct {
		name           string
		files          map[string][]byte
		packageManager string
		wantNil        bool
		wantName       string
		wantVersion    string
		wantRawVersion string
		wantSource     string
	}{
		{
			name:           "node-version file",
			files:          map[string][]byte{".node-version": []byte("22.14.0")},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "22.14.0",
		},
		{
			name:           "node-version without its leading v",
			files:          map[string][]byte{".node-version": []byte("v24.1.0")},
			packageManager: "pnpm",
			wantName:       "node",
			wantVersion:    "24.1.0",
		},
		{
			name:           "bun-version file",
			files:          map[string][]byte{".bun-version": []byte("1.3.11")},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "1.3",
		},
		{
			name: "both node-version and bun-version, npm PM prefers node",
			files: map[string][]byte{
				".node-version": []byte("22"),
				".bun-version":  []byte("1.3.11"),
			},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "22",
		},
		{
			name: "both node-version and bun-version, bun PM prefers bun",
			files: map[string][]byte{
				".node-version": []byte("22"),
				".bun-version":  []byte("1.3.11"),
			},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "1.3",
		},
		{
			name:           "nvmrc with lts skips, returns nil",
			files:          map[string][]byte{".nvmrc": []byte("lts/*")},
			packageManager: "pnpm",
			wantNil:        true,
		},
		{
			name:           "tool-versions with nodejs",
			files:          map[string][]byte{".tool-versions": []byte("nodejs 24.1.0")},
			packageManager: "yarn",
			wantName:       "node",
			wantVersion:    "24.1.0",
		},
		{
			name:           "tool-versions with bun",
			files:          map[string][]byte{".tool-versions": []byte("bun 1.3.11")},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "1.3",
		},
		{
			name:           "tool-versions with both nodejs and bun, npm PM prefers node",
			files:          map[string][]byte{".tool-versions": []byte("nodejs 24.1.0\nbun 1.3.11")},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "24.1.0",
		},
		{
			name:           "tool-versions with both nodejs and bun, bun PM prefers bun",
			files:          map[string][]byte{".tool-versions": []byte("nodejs 24.1.0\nbun 1.3.11")},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "1.3",
		},
		{
			name:           "package.json engines node range is sent as written",
			files:          map[string][]byte{"package.json": []byte(`{"engines":{"node":">=22"}}`)},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    ">=22",
		},
		{
			name:           "package.json engines bun",
			files:          map[string][]byte{"package.json": []byte(`{"engines":{"bun":">=1.0"}}`)},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "1.4",
		},
		{
			name:           "package.json engines bun ~1.0 resolves to a pinned minor, not the 1 alias",
			files:          map[string][]byte{"package.json": []byte(`{"engines":{"bun":"~1.0"}}`)},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "1.3",
		},
		{
			name:           "bun-version 1.4.2 resolves to 1.4",
			files:          map[string][]byte{".bun-version": []byte("1.4.2")},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "1.4",
		},
		{
			name:           "unparseable bun-version falls back to the pinned default, not the 1 alias",
			files:          map[string][]byte{".bun-version": []byte("latest")},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "1.4",
		},
		{
			name:           "bun-version 1 is read as 1.0, not the 1 alias",
			files:          map[string][]byte{".bun-version": []byte("1")},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "1.3",
		},
		{
			name:           "no files, returns nil",
			files:          map[string][]byte{},
			packageManager: "bun",
			wantNil:        true,
		},
		{
			name:           "node-version with an old version is sent as written",
			files:          map[string][]byte{".node-version": []byte("16.20.0")},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "16.20.0",
		},
		{
			name:           "nvmrc 25 is sent as written",
			files:          map[string][]byte{".nvmrc": []byte("25")},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "25",
		},
		{
			name:           "bun-version 2.0 denied returns empty",
			files:          map[string][]byte{".bun-version": []byte("2.0.0")},
			packageManager: "bun",
			wantName:       "bun",
			wantVersion:    "",
		},
		{
			name: "nvmrc with 25 + package.json engines >=22, pinning file is authoritative",
			files: map[string][]byte{
				".nvmrc":       []byte("25"),
				"package.json": []byte(`{"engines":{"node":">=22"}}`),
			},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "25",
		},
		{
			name:           "nvmrc takes over when node-version absent",
			files:          map[string][]byte{".nvmrc": []byte("24")},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "24",
		},
		{
			name:           "volta pin selects node",
			files:          map[string][]byte{"package.json": []byte(`{"volta":{"node":"24.17.0"}}`)},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "24.17.0",
			wantRawVersion: "24.17.0",
			wantSource:     "package.json volta.node",
		},
		{
			name:           "volta range is sent as written",
			files:          map[string][]byte{"package.json": []byte(`{"volta":{"node":"^22"}}`)},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "^22",
			wantSource:     "package.json volta.node",
		},
		{
			name: "nvmrc beats volta pin",
			files: map[string][]byte{
				".nvmrc":       []byte("22"),
				"package.json": []byte(`{"volta":{"node":"24.17.0"}}`),
			},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "22",
			wantSource:     ".nvmrc",
		},
		{
			name: "tool-versions beats volta pin",
			files: map[string][]byte{
				".tool-versions": []byte("nodejs 22.0.0"),
				"package.json":   []byte(`{"volta":{"node":"24.17.0"}}`),
			},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "22.0.0",
			wantSource:     ".tool-versions",
		},
		{
			name:           "volta pin beats engines.node range",
			files:          map[string][]byte{"package.json": []byte(`{"volta":{"node":"24.17.0"},"engines":{"node":">=22"}}`)},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "24.17.0",
			wantSource:     "package.json volta.node",
		},
		{
			name:           "volta pin with bun package manager still yields node",
			files:          map[string][]byte{"package.json": []byte(`{"volta":{"node":"24.17.0"}}`)},
			packageManager: "bun",
			wantName:       "node",
			wantVersion:    "24.17.0",
			wantSource:     "package.json volta.node",
		},
		{
			name:           "volta pin that is not a version is sent as written",
			files:          map[string][]byte{"package.json": []byte(`{"volta":{"node":"lts"},"engines":{"node":">=22"}}`)},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "lts",
			wantRawVersion: "lts",
			wantSource:     "package.json volta.node",
		},
		{
			name:           "empty node-version file returns nil",
			files:          map[string][]byte{".node-version": []byte("")},
			packageManager: "npm",
			wantNil:        true,
		},
		{
			name: "node-version 25 is sent as written, preferred over bun",
			files: map[string][]byte{
				".node-version": []byte("25"),
				".bun-version":  []byte("1.3.11"),
			},
			packageManager: "npm",
			wantName:       "node",
			wantVersion:    "25",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectEngine(tt.files, tt.packageManager)
			if tt.wantNil {
				if got != nil {
					t.Errorf("detectEngine() = %+v, want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("detectEngine returned nil")
			}
			if got.Engine == nil {
				t.Fatal("detectEngine().Engine is nil")
			}
			if got.Engine.Name != tt.wantName {
				t.Errorf("detectEngine().Engine.Name = %q, want %q", got.Engine.Name, tt.wantName)
			}
			if got.Engine.Version != tt.wantVersion {
				t.Errorf("detectEngine().Engine.Version = %q, want %q", got.Engine.Version, tt.wantVersion)
			}
			if tt.wantRawVersion != "" && got.RawVersion != tt.wantRawVersion {
				t.Errorf("detectEngine().RawVersion = %q, want %q", got.RawVersion, tt.wantRawVersion)
			}
			if tt.wantSource != "" && got.Source != tt.wantSource {
				t.Errorf("detectEngine().Source = %q, want %q", got.Source, tt.wantSource)
			}
		})
	}
}

// detectedNode returns the Node.js version detection sends for files and the
// source it names, or empty strings when it detects no Node.js.
func detectedNode(files map[string][]byte) (version, source string) {
	got := detectEngine(files, "npm")
	if got == nil || got.Engine == nil || got.Engine.Name != "node" {
		return "", ""
	}
	return got.Engine.Version, got.Source
}

func checkDetectedNode(t *testing.T, files map[string][]byte, wantVersion, wantSource string) {
	t.Helper()
	version, source := detectedNode(files)
	if version != wantVersion || source != wantSource {
		t.Errorf("detected Node.js (%q, %q), want (%q, %q)", version, source, wantVersion, wantSource)
	}
}

func TestDetectEngineNodeSources(t *testing.T) {
	tests := []struct {
		source string
		files  map[string][]byte
	}{
		{"package.json devEngines.runtime", map[string][]byte{"package.json": []byte(`{"devEngines":{"runtime":{"name":"node","version":"^26.13.0"}}}`)}},
		{"package.json engines.runtime", map[string][]byte{"package.json": []byte(`{"engines":{"runtime":{"name":"node","version":"^26.13.0"}}}`)}},
		{".node-version", map[string][]byte{".node-version": []byte("^26.13.0\n")}},
		{".nvmrc", map[string][]byte{".nvmrc": []byte("^26.13.0\n")}},
		{".tool-versions", map[string][]byte{".tool-versions": []byte("nodejs ^26.13.0\n")}},
		{"package.json volta.node", map[string][]byte{"package.json": []byte(`{"volta":{"node":"^26.13.0"}}`)}},
		{"package.json engines.node", map[string][]byte{"package.json": []byte(`{"engines":{"node":"^26.13.0"}}`)}},
	}
	for _, tt := range tests {
		t.Run(tt.source, func(t *testing.T) {
			checkDetectedNode(t, tt.files, "^26.13.0", tt.source)
		})
	}
}

func TestDetectEngineNodeOrder(t *testing.T) {
	files := map[string][]byte{
		".node-version":  []byte("22.1.0\n"),
		".nvmrc":         []byte("22.2.0\n"),
		".tool-versions": []byte("nodejs 22.3.0\n"),
	}
	packageJSON := map[string]string{
		"devEngines":     `"devEngines":{"runtime":{"name":"node","version":"22.0.0"}}`,
		"enginesRuntime": `"runtime":{"name":"node","version":"22.0.1"}`,
		"volta":          `"volta":{"node":"22.4.0"}`,
		"enginesNode":    `"node":"22.5.0"`,
	}
	writePackageJSON := func() {
		var engines []string
		for _, key := range []string{"enginesRuntime", "enginesNode"} {
			if field, ok := packageJSON[key]; ok {
				engines = append(engines, field)
			}
		}
		fields := []string{`"engines":{` + strings.Join(engines, ",") + `}`}
		for _, key := range []string{"devEngines", "volta"} {
			if field, ok := packageJSON[key]; ok {
				fields = append(fields, field)
			}
		}
		files["package.json"] = []byte("{" + strings.Join(fields, ",") + "}")
	}
	// Each step removes the source that won it, so the next one is up.
	steps := []struct {
		version, source string
		remove          func()
	}{
		{"22.0.0", "package.json devEngines.runtime", func() { delete(packageJSON, "devEngines") }},
		{"22.0.1", "package.json engines.runtime", func() { delete(packageJSON, "enginesRuntime") }},
		{"22.1.0", ".node-version", func() { delete(files, ".node-version") }},
		{"22.2.0", ".nvmrc", func() { delete(files, ".nvmrc") }},
		{"22.3.0", ".tool-versions", func() { delete(files, ".tool-versions") }},
		{"22.4.0", "package.json volta.node", func() { delete(packageJSON, "volta") }},
		{"22.5.0", "package.json engines.node", func() { delete(packageJSON, "enginesNode") }},
	}
	for _, step := range steps {
		writePackageJSON()
		checkDetectedNode(t, files, step.version, step.source)
		step.remove()
	}
	writePackageJSON()
	if got := detectEngine(files, "npm"); got != nil {
		t.Errorf("detectEngine() = %+v, want nil", got)
	}
}

func TestDetectEngineNodeSentAsWritten(t *testing.T) {
	tests := []struct {
		name, written, sent string
	}{
		{"an exact version", "24.11.0", "24.11.0"},
		{"a major", "24", "24"},
		{"a range", "^24.11.0", "^24.11.0"},
		{"a range with spaces", ">=22 <25", ">=22 <25"},
		{"a leading v", "v24.11.0", "24.11.0"},
		{"surrounding whitespace", "  v26\n", "26"},
		{"a value that is not a version", "lts/iron", "lts/iron"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pkg, err := json.Marshal(map[string]any{"devEngines": map[string]any{"runtime": map[string]any{"name": "node", "version": tt.written}}})
			if err != nil {
				t.Fatal(err)
			}
			checkDetectedNode(t, map[string][]byte{"package.json": pkg}, tt.sent, "package.json devEngines.runtime")
		})
	}

	t.Run("no source is reduced to a major", func(t *testing.T) {
		checkDetectedNode(t, map[string][]byte{".tool-versions": []byte("nodejs v24.11.1\n")}, "24.11.1", ".tool-versions")
		checkDetectedNode(t, map[string][]byte{".nvmrc": []byte("v22.12.0\n")}, "22.12.0", ".nvmrc")
		checkDetectedNode(t, map[string][]byte{"package.json": []byte(`{"volta":{"node":"24.17.0"},"engines":{"node":">=22.12.0"}}`)}, "24.17.0", "package.json volta.node")
		checkDetectedNode(t, map[string][]byte{"package.json": []byte(`{"engines":{"node":">=22.12.0"}}`)}, ">=22.12.0", "package.json engines.node")
	})

	t.Run("an engines.node value that is not a version", func(t *testing.T) {
		checkDetectedNode(t, map[string][]byte{"package.json": []byte(`{"engines":{"node":"lts"}}`)}, "lts", "package.json engines.node")
	})

	t.Run("a version file value that is not an alias", func(t *testing.T) {
		checkDetectedNode(t, map[string][]byte{".node-version": []byte("iron\n"), ".tool-versions": []byte("nodejs ref:v24.11.0\n")}, "iron", ".node-version")
		checkDetectedNode(t, map[string][]byte{".tool-versions": []byte("nodejs ref:v24.11.0\n")}, "ref:v24.11.0", ".tool-versions")
	})
}

func TestDetectEngineNodeSkipsValuesThatAreNotStrings(t *testing.T) {
	checkDetectedNode(t, map[string][]byte{
		"package.json":   []byte(`{"devEngines":{"runtime":{"name":"node","version":26}},"engines":{"runtime":{"name":"node","version":"  "},"node":22},"volta":{"node":""}}`),
		".node-version":  []byte("\n"),
		".tool-versions": []byte("nodejs 24.11.0\n"),
	}, "24.11.0", ".tool-versions")
}

func TestDetectEngineNodeAliases(t *testing.T) {
	aliases := []string{"lts/*", "lts/iron", "lts", "node", "stable", "latest"}
	for _, file := range []string{".node-version", ".nvmrc", ".tool-versions"} {
		for _, alias := range aliases {
			t.Run(file+" "+alias, func(t *testing.T) {
				content := alias + "\n"
				if file == ".tool-versions" {
					content = "nodejs " + content
				}
				checkDetectedNode(t, map[string][]byte{
					file:           []byte(content),
					"package.json": []byte(`{"engines":{"node":">=22"}}`),
				}, ">=22", "package.json engines.node")
			})
		}
	}
}

func TestDetectEngineRuntimeFields(t *testing.T) {
	tests := []struct {
		name        string
		packageJSON string
		files       map[string][]byte
		wantVersion string
		wantSource  string
	}{
		{
			name:        "the first node entry of an array",
			packageJSON: `{"devEngines":{"runtime":[{"name":"bun","version":"1.3.0"},{"name":"node","version":"^24.11.0","onFail":"download"},{"name":"node","version":"^26.13.0"}]}}`,
			wantVersion: "^24.11.0",
			wantSource:  "package.json devEngines.runtime",
		},
		{
			name:        "the first node entry with a non-empty string version",
			packageJSON: `{"devEngines":{"runtime":[{"name":"node"},{"name":"node","version":""},{"name":"node","version":"  "},{"name":"node","version":24},{"name":"node","version":"^24"}]}}`,
			wantVersion: "^24",
			wantSource:  "package.json devEngines.runtime",
		},
		{
			name:        "an entry whatever its onFail",
			packageJSON: `{"engines":{"runtime":{"name":"node","version":"^24.11.0","onFail":"ignore"}}}`,
			wantVersion: "^24.11.0",
			wantSource:  "package.json engines.runtime",
		},
		{
			name:        "an entry for another runtime is ignored",
			packageJSON: `{"devEngines":{"runtime":{"name":"deno","version":"^2.4.3"}},"engines":{"runtime":[{"name":"bun","version":"1.4.0"}]}}`,
			files:       map[string][]byte{".node-version": []byte("24.11.0\n")},
			wantVersion: "24.11.0",
			wantSource:  ".node-version",
		},
		{
			name:        "engines.runtime when devEngines.runtime names no Node.js",
			packageJSON: `{"devEngines":{"runtime":[{"name":"bun","version":"1.3.0"}]},"engines":{"runtime":[{"name":"node","version":">=22.12.0"}]}}`,
			wantVersion: ">=22.12.0",
			wantSource:  "package.json engines.runtime",
		},
		{
			name:        "a runtime field that is neither an object nor an array",
			packageJSON: `{"devEngines":{"runtime":"node"},"engines":{"node":">=22"}}`,
			wantVersion: ">=22",
			wantSource:  "package.json engines.node",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string][]byte{"package.json": []byte(tt.packageJSON)}
			for name, content := range tt.files {
				files[name] = content
			}
			checkDetectedNode(t, files, tt.wantVersion, tt.wantSource)
		})
	}

	t.Run("a bun runtime entry does not select Bun", func(t *testing.T) {
		files := map[string][]byte{"package.json": []byte(`{"devEngines":{"runtime":{"name":"bun","version":"1.4.0"}}}`)}
		if got := detectEngine(files, "bun"); got != nil {
			t.Errorf("detectEngine() = %+v, want nil", got)
		}
	})
}

// The lockfile's package manager still picks between a Node.js and a Bun
// candidate when Node.js comes from a runtime field.
func TestDetectEngineRuntimeFieldAndBun(t *testing.T) {
	files := map[string][]byte{
		"package.json": []byte(`{"devEngines":{"runtime":{"name":"node","version":"^24"}}}`),
		".bun-version": []byte("1.3.11"),
	}
	for packageManager, want := range map[string]EngineInfo{
		"pnpm": {Name: "node", Version: "^24"},
		"bun":  {Name: "bun", Version: "1.3"},
	} {
		t.Run(packageManager, func(t *testing.T) {
			got := detectEngine(files, packageManager)
			if got == nil || got.Engine == nil || *got.Engine != want {
				t.Errorf("detectEngine() = %+v, want engine %+v", got, want)
			}
		})
	}
}

// With an npm, pnpm or yarn lockfile, a Node.js value that is sent as written
// or read from a runtime field wins over a Bun pin. A skipped alias leaves the
// Bun pin to decide.
func TestDetectEngineNodeValueAndBunPin(t *testing.T) {
	tests := []struct {
		name  string
		files map[string][]byte
		want  EngineInfo
	}{
		{
			name:  "engines.node that is not a version",
			files: map[string][]byte{"package.json": []byte(`{"engines":{"node":"lts"}}`), ".bun-version": []byte("1.3.11")},
			want:  EngineInfo{Name: "node", Version: "lts"},
		},
		{
			name:  "an alias in .node-version",
			files: map[string][]byte{".node-version": []byte("lts/*"), ".bun-version": []byte("1.3.11")},
			want:  EngineInfo{Name: "bun", Version: "1.3"},
		},
		{
			name:  "an alias in .tool-versions",
			files: map[string][]byte{".tool-versions": []byte("nodejs lts\nbun 1.3.11")},
			want:  EngineInfo{Name: "bun", Version: "1.3"},
		},
		{
			name:  "a devEngines.runtime entry",
			files: map[string][]byte{"package.json": []byte(`{"devEngines":{"runtime":{"name":"node","version":"^24"}}}`), ".bun-version": []byte("1.3.11")},
			want:  EngineInfo{Name: "node", Version: "^24"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectEngine(tt.files, "npm")
			if got == nil || got.Engine == nil || *got.Engine != tt.want {
				t.Errorf("detectEngine() = %+v, want engine %+v", got, tt.want)
			}
		})
	}
}
