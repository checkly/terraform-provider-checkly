package provider

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccPlaywrightCodeBundleNonExistingFile(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_playwright_code_bundle" "test" {
					prebuilt_archive = {
						file = "../../fixtures/does-not-exist.tar.gz"
					}
				}
			`,
			ExpectError: regexp.MustCompile(`non-existing file`),
		},
	})
}

func TestAccPlaywrightCodeBundleEmptyPrebuiltArchive(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_playwright_code_bundle" "test" {
					prebuilt_archive = {}
				}
			`,
			ExpectError: regexp.MustCompile(`attribute "file" is\s+required`),
		},
	})
}

func TestAccPlaywrightCodeBundleZipArchive(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_playwright_code_bundle" "test" {
					prebuilt_archive = {
						file = "../../fixtures/playwright-project.zip"
					}
				}
			`,
			ExpectError: regexp.MustCompile(`appears to be a \.zip archive`),
		},
	})
}

func TestAccPlaywrightCodeBundleInvalidArchiveFormat(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_playwright_code_bundle" "test" {
					prebuilt_archive = {
						file = "../../fixtures/not-a-gzip-archive.tar"
					}
				}
			`,
			ExpectError: regexp.MustCompile(`is not a valid \.tar\.gz archive`),
		},
	})
}

func TestAccPlaywrightCodeBundleNoLockfile(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_playwright_code_bundle" "test" {
					prebuilt_archive = {
						file = "../../fixtures/playwright-project-no-lockfile.tar.gz"
					}
				}
			`,
			ExpectError: regexp.MustCompile(`no lockfile found at the root of the archive`),
		},
	})
}

func TestAccPlaywrightCodeBundleNoPlaywrightInLockfile(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_playwright_code_bundle" "test" {
					prebuilt_archive = {
						file = "../../fixtures/playwright-project-no-playwright.tar.gz"
					}
				}
			`,
			ExpectError: regexp.MustCompile(`the lockfile does not contain @playwright/test`),
		},
	})
}

func TestAccPlaywrightCodeBundleBrokenSymlink(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_playwright_code_bundle" "test" {
					prebuilt_archive = {
						file = "../../fixtures/playwright-project-broken-symlink.tar.gz"
					}
				}
			`,
			ExpectError: regexp.MustCompile(`the target escapes the archive root`),
		},
	})
}

func TestIsPlaywrightConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		want bool
	}{
		{"playwright.config.ts", true},
		{"playwright.config.js", true},
		{"playwright.config.mjs", true},
		{"playwright.config.cjs", true},
		{"playwright.config.mts", true},
		{"playwright.config.cts", true},
		{"playwright-ct.config.ts", true},
		{"packages/e2e/playwright.config.ts", true},
		{"package.json", false},
		{"playwright.ts", false},
		{"playwright.config.yaml", false},
		{"notplaywright.config.ts", false},
		{"playwright.config.", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := isPlaywrightConfig(tt.name); got != tt.want {
				t.Errorf("isPlaywrightConfig(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestDetectWorkingDir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		file string
		want string
	}{
		{
			name: "flat project at root",
			file: "../../fixtures/playwright-project-pnpm.tar.gz",
			want: ".",
		},
		{
			name: "monorepo with nested config",
			file: "../../fixtures/playwright-project-monorepo-pnpm.tar.gz",
			want: "packages/e2e",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{
				File: tt.file,
			}

			got, err := attr.DetectWorkingDir()
			if err != nil {
				t.Fatalf("DetectWorkingDir failed: %v", err)
			}
			if got != tt.want {
				t.Errorf("DetectWorkingDir() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestInspectLockfile(t *testing.T) {
	t.Parallel()

	fixtures := []struct {
		name           string
		file           string
		packageManager string
	}{
		{"npm", "../../fixtures/playwright-project-npm.tar.gz", "npm"},
		{"pnpm", "../../fixtures/playwright-project-pnpm.tar.gz", "pnpm"},
		{"yarn", "../../fixtures/playwright-project-yarn.tar.gz", "yarn"},
		{"bun", "../../fixtures/playwright-project-bun.tar.gz", "bun"},
	}

	for _, fixture := range fixtures {
		t.Run(fixture.name, func(t *testing.T) {
			t.Parallel()

			attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{
				File: fixture.file,
			}

			info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
			if err != nil {
				t.Fatalf("InspectLockfile failed: %v", err)
			}
			if info == nil {
				t.Fatal("InspectLockfile returned nil")
			}

			if info.PackageManager != fixture.packageManager {
				t.Errorf("PackageManager = %q, want %q", info.PackageManager, fixture.packageManager)
			}

			if info.PackageVersion != "1.58.2" {
				t.Errorf("PackageVersion = %q, want %q", info.PackageVersion, "1.58.2")
			}

			if info.ChecksumSha256 == "" {
				t.Error("ChecksumSha256 is empty")
			}
		})
	}

	t.Run("pnpm with environment and dependency documents", func(t *testing.T) {
		t.Parallel()

		archive := buildTarGz(t, []tarEntry{
			{name: "pnpm-lock.yaml", content: []byte(`---
lockfileVersion: '9.0'
importers:
  .:
    packageManagerDependencies:
      pnpm:
        specifier: 12.3.4
        version: 12.3.4
packages:
  pnpm@12.3.4: {}
---
lockfileVersion: '9.0'
importers:
  .:
    devDependencies:
      '@playwright/test':
        specifier: ^1.58.2
        version: 1.58.2
packages:
  '@playwright/test@1.58.2': {}
`)},
		})
		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{File: archive}

		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile failed: %v", err)
		}
		if info == nil {
			t.Fatal("InspectLockfile returned nil")
		}
		if info.PackageManager != "pnpm" {
			t.Errorf("PackageManager = %q, want %q", info.PackageManager, "pnpm")
		}
		if info.PackageVersion != "1.58.2" {
			t.Errorf("PackageVersion = %q, want %q", info.PackageVersion, "1.58.2")
		}
		if info.ChecksumSha256 == "" {
			t.Error("ChecksumSha256 is empty")
		}
	})

	t.Run("lockfile without @playwright/test", func(t *testing.T) {
		t.Parallel()

		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{
			File: "../../fixtures/playwright-project-no-playwright.tar.gz",
		}

		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile returned unexpected error: %v", err)
		}
		if info == nil {
			t.Fatal("InspectLockfile returned nil, expected LockfileInfo with empty PackageVersion")
		}
		if info.PackageManager != "npm" {
			t.Errorf("PackageManager = %q, want %q", info.PackageManager, "npm")
		}
		if info.PackageVersion != "" {
			t.Errorf("PackageVersion = %q, want empty string", info.PackageVersion)
		}
	})

	t.Run("bun.lockb only returns unsupported error", func(t *testing.T) {
		t.Parallel()

		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{
			File: "../../fixtures/playwright-project-bun-lockb.tar.gz",
		}

		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if !errors.Is(err, ErrUnsupportedBunLockb) {
			t.Fatalf("InspectLockfile error = %v, want ErrUnsupportedBunLockb", err)
		}
		if info != nil {
			t.Errorf("InspectLockfile returned %+v, want nil", info)
		}
	})

	t.Run("bun.lock takes precedence over bun.lockb", func(t *testing.T) {
		t.Parallel()

		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{
			File: "../../fixtures/playwright-project-bun-with-lockb.tar.gz",
		}

		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile failed: %v", err)
		}
		if info == nil {
			t.Fatal("InspectLockfile returned nil")
		}
		if info.PackageManager != "bun" {
			t.Errorf("PackageManager = %q, want %q", info.PackageManager, "bun")
		}
		if info.PackageVersion != "1.58.2" {
			t.Errorf("PackageVersion = %q, want %q", info.PackageVersion, "1.58.2")
		}
	})

	t.Run("no lockfile in archive", func(t *testing.T) {
		t.Parallel()

		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{
			File: "../../fixtures/playwright-project-no-lockfile.tar.gz",
		}

		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile returned unexpected error: %v", err)
		}
		if info != nil {
			t.Fatalf("InspectLockfile returned %+v, want nil", info)
		}
	})

	// Verify all three fixtures produce the same detected values
	// (except checksum, which differs per lockfile format).
	t.Run("consistent values across fixtures", func(t *testing.T) {
		var versions []string
		for _, fixture := range fixtures {
			attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{
				File: fixture.file,
			}

			info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
			if err != nil {
				t.Fatalf("InspectLockfile(%s) failed: %v", fixture.name, err)
			}

			versions = append(versions, info.PackageVersion)
		}

		for i := 1; i < len(versions); i++ {
			if versions[i] != versions[0] {
				t.Errorf(
					"PackageVersion mismatch: %s=%q vs %s=%q",
					fixtures[0].name, versions[0],
					fixtures[i].name, versions[i],
				)
			}
		}
	})

	t.Run("different archive produces different checksum", func(t *testing.T) {
		t.Parallel()

		pnpm := PlaywrightCodeBundlePrebuiltArchiveAttribute{
			File: "../../fixtures/playwright-project-pnpm.tar.gz",
		}
		pnpmNext := PlaywrightCodeBundlePrebuiltArchiveAttribute{
			File: "../../fixtures/playwright-project-pnpm-playwright-next.tar.gz",
		}

		infoPnpm, err := pnpm.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile(pnpm) failed: %v", err)
		}

		infoPnpmNext, err := pnpmNext.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile(pnpm-next) failed: %v", err)
		}

		if infoPnpm.ChecksumSha256 == infoPnpmNext.ChecksumSha256 {
			t.Errorf("expected different checksums, both are %q", infoPnpm.ChecksumSha256)
		}
	})
}

type tarEntry struct {
	name    string
	content []byte

	// typeflag defaults to tar.TypeReg when left zero. Note that a zero byte
	// is tar.TypeRegA, not tar.TypeReg.
	typeflag byte

	// linkname is the target of a symbolic or hard link entry.
	linkname string
}

func buildTarGz(t *testing.T, entries []tarEntry) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "archive.tar.gz")
	f, err := os.Create(p)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)

	for _, e := range entries {
		typeflag := e.typeflag
		if typeflag == 0 {
			typeflag = tar.TypeReg
		}

		hdr := &tar.Header{
			Name:     e.name,
			Mode:     0644,
			Typeflag: typeflag,
			Linkname: e.linkname,
		}
		if typeflag == tar.TypeReg {
			hdr.Size = int64(len(e.content))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header %q: %v", e.name, err)
		}
		if typeflag == tar.TypeReg {
			if _, err := tw.Write(e.content); err != nil {
				t.Fatalf("write body %q: %v", e.name, err)
			}
		}
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
	return p
}

const syntheticPackageLock = `{
  "name": "example",
  "version": "1.0.0",
  "lockfileVersion": 3,
  "packages": {
    "": {"name": "example", "version": "1.0.0", "dependencies": {"@playwright/test": "1.58.2"}},
    "node_modules/@playwright/test": {"version": "1.58.2"}
  }
}`

func inspectWithExcludedVersion(t *testing.T, file string) *LockfileInfo {
	t.Helper()
	attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{File: file}
	info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{
		PackageJSONExcludedFields: []string{"version"},
	})
	if err != nil {
		t.Fatalf("InspectLockfile failed: %v", err)
	}
	if info == nil {
		t.Fatalf("InspectLockfile returned nil")
	}
	return info
}

func TestInspectLockfileChecksumIncludesPackageJSON(t *testing.T) {
	t.Parallel()

	t.Run("excluded top-level field ignored", func(t *testing.T) {
		t.Parallel()

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"example","version":"1.0.0"}`)},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"example","version":"2.0.0"}`)},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 != inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("checksum should be stable when only an excluded field changes")
		}
	})

	t.Run("non-excluded field affects checksum", func(t *testing.T) {
		t.Parallel()

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"example","version":"1.0.0"}`)},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"renamed","version":"1.0.0"}`)},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 == inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("checksum should change when a non-excluded field changes")
		}
	})

	t.Run("package.json inside node_modules is ignored", func(t *testing.T) {
		t.Parallel()

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"example","version":"1.0.0"}`)},
			{name: "node_modules/@playwright/test/package.json", content: []byte(`{"name":"@playwright/test","main":"index.js"}`)},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"example","version":"1.0.0"}`)},
			{name: "node_modules/@playwright/test/package.json", content: []byte(`{"name":"different","main":"other.js"}`)},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 != inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("package.json inside node_modules should not contribute to checksum")
		}
	})

	t.Run("nested package.json outside node_modules is included", func(t *testing.T) {
		t.Parallel()

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
			{name: "packages/e2e/package.json", content: []byte(`{"name":"e2e"}`)},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 == inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("adding a nested package.json should change the checksum")
		}
	})

	t.Run("whitespace and key order are canonicalized", func(t *testing.T) {
		t.Parallel()

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"example","scripts":{"test":"playwright test"}}`)},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte("{\n  \"scripts\": { \"test\": \"playwright test\" },\n  \"name\": \"example\"\n}\n")},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 != inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("checksum should match regardless of whitespace or key order")
		}
	})

	t.Run("tar entry order does not affect checksum", func(t *testing.T) {
		t.Parallel()

		rootPkg := []byte(`{"name":"root"}`)
		nestedPkg := []byte(`{"name":"nested"}`)

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: rootPkg},
			{name: "packages/e2e/package.json", content: nestedPkg},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "packages/e2e/package.json", content: nestedPkg},
			{name: "package.json", content: rootPkg},
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 != inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("checksum should be stable regardless of tar entry order")
		}
	})
}

// TestComposeBundleChecksumNpmrcCrossLanguageParity pins the checksum against
// digests produced by the Checkly CLI's composeCacheHash
// (packages/cli/src/services/check-parser/cache-hash.ts) for the exact same
// records. The CLI and this provider must compute identical bundle checksums so
// the backend reuses one cached dependency-install layer regardless of which
// tool deployed the Playwright Check Suite. If either constant below changes,
// the two implementations have diverged — reconcile them, do not just update
// the constant.
func TestComposeBundleChecksumNpmrcCrossLanguageParity(t *testing.T) {
	t.Parallel()

	lockHash := sha256.Sum256([]byte("lock-bytes"))
	pkgs := []packageJSONEntry{{path: "package.json", raw: []byte(`{"name":"root"}`)}}
	npmrcs := []npmrcEntry{
		{path: ".npmrc", raw: []byte("registry=https://example.com/\n")},
		{path: "packages/app/.npmrc", raw: []byte("@scope:registry=https://npm.example.com/\n")},
	}

	const (
		wantWithNpmrc = "59c13ea869c6b9730ed183aeb880959bd98de1f17fc44ca426cd7c53a6afa148"
		wantNoNpmrc   = "dd362bae9c06091691f72b3a73e4f5f4d4861518629e85ed9fd08221d655f204"
	)

	got, err := composeBundleChecksum("package-lock.json", lockHash[:], pkgs, npmrcs, []string{"version"})
	if err != nil {
		t.Fatalf("composeBundleChecksum: %v", err)
	}
	if got != wantWithNpmrc {
		t.Errorf("checksum with .npmrc = %q, want %q (diverged from Checkly CLI)", got, wantWithNpmrc)
	}

	// Omitting .npmrc must be a no-op relative to a bundle that never had one,
	// matching the CLI (which writes zero npmrc records when there are none).
	gotNoNpmrc, err := composeBundleChecksum("package-lock.json", lockHash[:], pkgs, nil, []string{"version"})
	if err != nil {
		t.Fatalf("composeBundleChecksum: %v", err)
	}
	if gotNoNpmrc != wantNoNpmrc {
		t.Errorf("checksum without .npmrc = %q, want %q (diverged from Checkly CLI)", gotNoNpmrc, wantNoNpmrc)
	}
	if got == gotNoNpmrc {
		t.Error("adding .npmrc records should change the checksum")
	}
}

func TestInspectLockfileChecksumIncludesNpmrc(t *testing.T) {
	t.Parallel()

	t.Run("adding an .npmrc changes the checksum", func(t *testing.T) {
		t.Parallel()

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
			{name: ".npmrc", content: []byte("registry=https://example.com/\n")},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 == inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("adding an .npmrc should change the checksum")
		}
	})

	t.Run("editing an .npmrc changes the checksum", func(t *testing.T) {
		t.Parallel()

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
			{name: ".npmrc", content: []byte("registry=https://a.example.com/\n")},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
			{name: ".npmrc", content: []byte("registry=https://b.example.com/\n")},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 == inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("changing .npmrc content should change the checksum")
		}
	})

	t.Run("a nested .npmrc outside node_modules is included", func(t *testing.T) {
		t.Parallel()

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
			{name: ".npmrc", content: []byte("registry=https://example.com/\n")},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
			{name: ".npmrc", content: []byte("registry=https://example.com/\n")},
			{name: "packages/app/.npmrc", content: []byte("@scope:registry=https://npm.example.com/\n")},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 == inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("a nested .npmrc should change the checksum")
		}
	})

	t.Run("an .npmrc inside node_modules is ignored", func(t *testing.T) {
		t.Parallel()

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
			{name: "node_modules/some-pkg/.npmrc", content: []byte("registry=https://example.com/\n")},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 != inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("an .npmrc inside node_modules should not contribute to the checksum")
		}
	})

	t.Run("tar entry order does not affect the checksum", func(t *testing.T) {
		t.Parallel()

		rootNpmrc := []byte("registry=https://example.com/\n")
		nestedNpmrc := []byte("@scope:registry=https://npm.example.com/\n")

		a := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
			{name: ".npmrc", content: rootNpmrc},
			{name: "packages/app/.npmrc", content: nestedNpmrc},
		})
		b := buildTarGz(t, []tarEntry{
			{name: "packages/app/.npmrc", content: nestedNpmrc},
			{name: ".npmrc", content: rootNpmrc},
			{name: "package.json", content: []byte(`{"name":"root"}`)},
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
		})

		if inspectWithExcludedVersion(t, a).ChecksumSha256 != inspectWithExcludedVersion(t, b).ChecksumSha256 {
			t.Error("checksum should be stable regardless of tar entry order")
		}
	})
}

func TestInspectLockfileDetectsEngine(t *testing.T) {
	t.Parallel()

	t.Run("node-version file selects node", func(t *testing.T) {
		t.Parallel()
		archive := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"test","dependencies":{"@playwright/test":"1.58.2"}}`)},
			{name: ".node-version", content: []byte("24.1.0")},
		})
		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{File: archive}
		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile failed: %v", err)
		}
		if info.Engine != "node" {
			t.Errorf("Engine = %q, want %q", info.Engine, "node")
		}
		if info.EngineVersion != "24.1.0" {
			t.Errorf("EngineVersion = %q, want %q", info.EngineVersion, "24.1.0")
		}
	})

	t.Run("bun-version file selects bun", func(t *testing.T) {
		t.Parallel()
		archive := buildTarGz(t, []tarEntry{
			{name: "bun.lock", content: []byte(`{"packages":{"":{},"@playwright/test@1.58.2":["@playwright/test@1.58.2","",{},""]}}`)},
			{name: "package.json", content: []byte(`{"name":"test","dependencies":{"@playwright/test":"1.58.2"}}`)},
			{name: ".bun-version", content: []byte("1.3.11")},
		})
		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{File: archive}
		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile failed: %v", err)
		}
		if info.Engine != "bun" {
			t.Errorf("Engine = %q, want %q", info.Engine, "bun")
		}
		if info.EngineVersion != "1.3" {
			t.Errorf("EngineVersion = %q, want %q", info.EngineVersion, "1.3")
		}
	})

	t.Run("no version file leaves engine empty", func(t *testing.T) {
		t.Parallel()
		archive := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"test","dependencies":{"@playwright/test":"1.58.2"}}`)},
		})
		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{File: archive}
		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile failed: %v", err)
		}
		if info.Engine != "" {
			t.Errorf("Engine = %q, want empty", info.Engine)
		}
		if info.EngineVersion != "" {
			t.Errorf("EngineVersion = %q, want empty", info.EngineVersion)
		}
	})

	t.Run("tool-versions with nodejs", func(t *testing.T) {
		t.Parallel()
		archive := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"test","dependencies":{"@playwright/test":"1.58.2"}}`)},
			{name: ".tool-versions", content: []byte("nodejs 24.1.0\npython 3.12.0")},
		})
		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{File: archive}
		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile failed: %v", err)
		}
		if info.Engine != "node" {
			t.Errorf("Engine = %q, want %q", info.Engine, "node")
		}
		if info.EngineVersion != "24.1.0" {
			t.Errorf("EngineVersion = %q, want %q", info.EngineVersion, "24.1.0")
		}
	})

	t.Run("package.json volta.node pin beats engines.node", func(t *testing.T) {
		t.Parallel()
		archive := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"test","dependencies":{"@playwright/test":"1.58.2"},"volta":{"node":"24.17.0"},"engines":{"node":">=22"}}`)},
		})
		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{File: archive}
		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile failed: %v", err)
		}
		if info.Engine != "node" {
			t.Errorf("Engine = %q, want %q", info.Engine, "node")
		}
		if info.EngineVersion != "24.17.0" {
			t.Errorf("EngineVersion = %q, want %q", info.EngineVersion, "24.17.0")
		}
		if info.EngineSource != "package.json volta.node" {
			t.Errorf("EngineSource = %q, want %q", info.EngineSource, "package.json volta.node")
		}
	})

	t.Run("package.json engines.node", func(t *testing.T) {
		t.Parallel()
		archive := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"test","dependencies":{"@playwright/test":"1.58.2"},"engines":{"node":">=22"}}`)},
		})
		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{File: archive}
		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile failed: %v", err)
		}
		if info.Engine != "node" {
			t.Errorf("Engine = %q, want %q", info.Engine, "node")
		}
		if info.EngineVersion != ">=22" {
			t.Errorf("EngineVersion = %q, want %q", info.EngineVersion, ">=22")
		}
	})

	t.Run("package.json devEngines.runtime beats the version files", func(t *testing.T) {
		t.Parallel()
		archive := buildTarGz(t, []tarEntry{
			{name: "package-lock.json", content: []byte(syntheticPackageLock)},
			{name: "package.json", content: []byte(`{"name":"test","dependencies":{"@playwright/test":"1.58.2"},"devEngines":{"runtime":[{"name":"node","version":"^24.11.0","onFail":"download"}]}}`)},
			{name: ".nvmrc", content: []byte("22")},
		})
		attr := PlaywrightCodeBundlePrebuiltArchiveAttribute{File: archive}
		info, err := attr.InspectLockfile("@playwright/test", InspectLockfileOptions{})
		if err != nil {
			t.Fatalf("InspectLockfile failed: %v", err)
		}
		if info.Engine != "node" || info.EngineVersion != "^24.11.0" || info.EngineSource != "package.json devEngines.runtime" {
			t.Errorf("engine = (%q, %q, %q), want (%q, %q, %q)", info.Engine, info.EngineVersion, info.EngineSource, "node", "^24.11.0", "package.json devEngines.runtime")
		}
	})
}

// Metadata stored by the previous provider version keeps its value when the
// archive still yields the same values, so upgrading the provider uploads no
// bundle. A Node.js version that the previous version reduced to a major
// replaces the bundle once.
func TestPlaywrightCodeBundleMetadataPlanModifierAfterUpgrade(t *testing.T) {
	ctx := context.Background()

	var schemaResp fwresource.SchemaResponse
	NewPlaywrightCodeBundleResource().Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	s := schemaResp.Schema

	tests := []struct {
		name string
		// file is the engine version file or the root package.json of the
		// archive.
		file tarEntry
		// previous changes the metadata to what the previous provider
		// version stored for the archive.
		previous    func(*PlaywrightCodeBundleMetadata)
		wantReplace bool
	}{
		{
			name:     "same value",
			file:     tarEntry{name: ".nvmrc", content: []byte("22")},
			previous: func(m *PlaywrightCodeBundleMetadata) {},
		},
		{
			name: "same value stored with its raw form",
			file: tarEntry{name: "package.json", content: []byte(`{"name":"test","dependencies":{"@playwright/test":"1.58.2"},"engines":{"node":"v22"}}`)},
			previous: func(m *PlaywrightCodeBundleMetadata) {
				m.EngineRawVersion = "v22"
			},
		},
		{
			name: "value reduced to a major",
			file: tarEntry{name: ".nvmrc", content: []byte("22.14.0")},
			previous: func(m *PlaywrightCodeBundleMetadata) {
				m.EngineVersion = "22"
			},
			wantReplace: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entries := []tarEntry{{name: "package-lock.json", content: []byte(syntheticPackageLock)}}
			if tt.file.name != "package.json" {
				entries = append(entries, tarEntry{name: "package.json", content: []byte(`{"name":"test","dependencies":{"@playwright/test":"1.58.2"}}`)})
			}
			file := buildTarGz(t, append(entries, tt.file))
			archive := &PlaywrightCodeBundlePrebuiltArchiveAttribute{File: file}
			checksum, err := archive.ChecksumSha256()
			if err != nil {
				t.Fatal(err)
			}
			var diags diag.Diagnostics
			current := playwrightCodeBundleComputeMetadata(archive, checksum, &diags)
			if diags.HasError() {
				t.Fatal(diags)
			}
			previous := *current
			previous.Version = 7
			tt.previous(&previous)
			state := types.StringValue(previous.EncodeToString())

			plan := tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
			if diags := plan.SetAttribute(ctx, path.Root(playwrightPrebuiltArchiveAttributeName).AtName("file"), file); diags.HasError() {
				t.Fatal(diags)
			}
			resp := planmodifier.StringResponse{PlanValue: state}
			playwrightCodeBundleMetadataPlanModifier{}.PlanModifyString(ctx, planmodifier.StringRequest{
				Path:        path.Root(playwrightMetadataAttributeName),
				Plan:        plan,
				StateValue:  state,
				ConfigValue: types.StringNull(),
				PlanValue:   state,
			}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}

			if resp.RequiresReplace != tt.wantReplace {
				t.Errorf("RequiresReplace = %v, want %v", resp.RequiresReplace, tt.wantReplace)
			}
			want := state
			if tt.wantReplace {
				want = types.StringValue(current.EncodeToString())
			}
			if !resp.PlanValue.Equal(want) {
				planned, _ := PlaywrightCodeBundleMetadataFromString(resp.PlanValue.ValueString())
				t.Errorf("planned metadata %+v, want %s", planned, want)
			}
		})
	}
}
