package provider

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/checkly/checkly-go-sdk/v2"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	fwresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const playwrightCheckSuiteBase = `
	resource "checkly_playwright_code_bundle" "test" {
		prebuilt_archive = {
			file = "../../fixtures/playwright-project-pnpm.tar.gz"
		}
	}
`

func TestAccPlaywrightCheckSuiteWithEnvironmentVariable(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with env vars"
					description               = "Playwright check description"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						steps = {
							install = {
								command = "pnpm i"
							}

							test = {
								command = "pnpm playwright test"
							}
						}

						playwright = {
							version = "1.56.1"
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}

					environment_variables = [
						{
							key    = "FOO"
							value  = "bar"
							locked = false
						},
						{
							key    = "SECRET"
							value  = "s3cr3t"
							locked = true
						},
					]
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"description",
					"Playwright check description",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"environment_variables.#",
					"2",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"environment_variables.0.key",
					"FOO",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"environment_variables.0.value",
					"bar",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"environment_variables.0.locked",
					"false",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"environment_variables.1.key",
					"SECRET",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"environment_variables.1.value",
					"s3cr3t",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"environment_variables.1.locked",
					"true",
				),
			),
		},
		{
			ResourceName:      "checkly_playwright_check_suite.test",
			ImportState:       true,
			ImportStateVerify: true,
			// The bundle attachment exists only in Terraform state: its
			// metadata is computed from the local archive and the API never
			// returns it, so an imported check has no bundle until the next
			// apply attaches the configured one.
			ImportStateVerifyIgnore: []string{"bundle"},
		},
	})
}

func TestAccPlaywrightCheckSuiteDescriptionRemoval(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check description removal"
					description               = "Playwright check description"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.TestCheckResourceAttr(
				"checkly_playwright_check_suite.test",
				"description",
				"Playwright check description",
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check description removal"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.TestCheckResourceAttr(
				"checkly_playwright_check_suite.test",
				"description",
				"",
			),
		},
	})
}

// TestAccPlaywrightCheckSuitePrivateLocationsOnly verifies that a suite
// running only in a private location, with locations omitted, applies
// cleanly and leaves no diff after refresh.
func TestAccPlaywrightCheckSuitePrivateLocationsOnly(t *testing.T) {
	// Private location slugs are unique per account and limited to 30
	// characters, so a short random suffix avoids collisions between runs.
	slug := fmt.Sprintf("tf-pw-private-%d", acctest.RandInt()%100000)
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + fmt.Sprintf(`
				resource "checkly_private_location" "test" {
					name      = %[1]q
					slug_name = %[1]q
				}

				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check private locations only"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					private_locations         = [checkly_private_location.test.slug_name]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`, slug),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr("checkly_playwright_check_suite.test", "private_locations.#", "1"),
			),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				},
			},
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("checkly_playwright_check_suite.test", tfjsonpath.New("locations"), emptySet),
			},
		},
	})
}

func TestAccPlaywrightCheckSuiteBundleChange(t *testing.T) {
	pnpmBundle := `
		resource "checkly_playwright_code_bundle" "test" {
			prebuilt_archive = {
				file = "../../fixtures/playwright-project-pnpm.tar.gz"
			}
		}
	`

	pnpmNextBundle := `
		resource "checkly_playwright_code_bundle" "test" {
			prebuilt_archive = {
				file = "../../fixtures/playwright-project-pnpm-playwright-next.tar.gz"
			}
		}
	`

	checkSuite := `
		resource "checkly_playwright_check_suite" "test" {
			name                      = "PW Check bundle change"
			activated                 = true
			frequency                 = 720
			use_global_alert_settings = true
			locations                 = ["us-east-1"]

			bundle = {
				id       = checkly_playwright_code_bundle.test.id
				metadata = checkly_playwright_code_bundle.test.metadata
			}
		}
	`

	accTestCase(t, []resource.TestStep{
		// Step 1: Use the pnpm fixture.
		{
			Config: pnpmBundle + checkSuite,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.58.2",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.test.command",
					playwrightCheckSuiteDefaultTestCommands["pnpm"],
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					".",
				),
			),
		},
		// Step 2: Swap to a different archive — auto-detected values should
		// update. A new archive replaces the code bundle, while the check
		// suite that references it is updated in place.
		{
			Config: pnpmNextBundle + checkSuite,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("checkly_playwright_code_bundle.test", plancheck.ResourceActionReplace),
					plancheck.ExpectResourceAction("checkly_playwright_check_suite.test", plancheck.ResourceActionUpdate),
				},
			},
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.59.0-alpha-1774287265000",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.test.command",
					playwrightCheckSuiteDefaultTestCommands["pnpm"],
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					".",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteWithoutRuntime(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check without runtime"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.58.2",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					fmt.Sprintf("%d", len(playwrightCheckSuiteDefaultBrowsers)),
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					".",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteWithExplicitVersion(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with explicit version"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						playwright = {
							version = "1.56.1"
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.56.1",
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with explicit version"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						playwright = {}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.58.2",
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with explicit version"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.58.2",
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with explicit version"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.58.2",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteVersionRemovedWithDevicesKept(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check version removed devices kept"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						playwright = {
							version = "1.56.1"
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.56.1",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					"1",
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check version removed devices kept"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						playwright = {
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.58.2",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					"1",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteWithExplicitDevices(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with explicit devices"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						playwright = {
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					"1",
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with explicit devices"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						playwright = {}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					fmt.Sprintf("%d", len(playwrightCheckSuiteDefaultBrowsers)),
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with explicit devices"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					fmt.Sprintf("%d", len(playwrightCheckSuiteDefaultBrowsers)),
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with explicit devices"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					fmt.Sprintf("%d", len(playwrightCheckSuiteDefaultBrowsers)),
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteTestCommand(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		// Step 1: No explicit test command — auto-detected from pnpm lockfile.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check test command"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.test.command",
					playwrightCheckSuiteDefaultTestCommands["pnpm"],
				),
			),
		},
		// Step 2: Explicit custom test command — should be preserved.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check test command"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						steps = {
							test = {
								command = "pnpm playwright test --workers=4"
							}
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.test.command",
					"pnpm playwright test --workers=4",
				),
			),
		},
		// Step 3: Remove explicit test command — falls back to auto-detected.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check test command"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.test.command",
					playwrightCheckSuiteDefaultTestCommands["pnpm"],
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteInstallCommand(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		// Step 1: Set an explicit install command.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check install command"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						steps = {
							install = {
								command = "pnpm install --frozen-lockfile"
							}
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.install.command",
					"pnpm install --frozen-lockfile",
				),
			),
		},
		// Step 2: Remove the install command — should be unset.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check install command"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckNoResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.install.command",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteInstallCommandPreservedAcrossChanges(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		// Step 1: Set install command alongside an explicit playwright version.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check install preserved"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						steps = {
							install = {
								command = "pnpm install --frozen-lockfile"
							}
						}

						playwright = {
							version = "1.56.1"
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.install.command",
					"pnpm install --frozen-lockfile",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.56.1",
				),
			),
		},
		// Step 2: Change the playwright version — install command should be preserved.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check install preserved"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						steps = {
							install = {
								command = "pnpm install --frozen-lockfile"
							}
						}

						playwright = {
							version = "1.58.2"
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.install.command",
					"pnpm install --frozen-lockfile",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.58.2",
				),
			),
		},
		// Step 3: Remove the playwright version (fall back to auto-detect) — install command should still be preserved.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check install preserved"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						steps = {
							install = {
								command = "pnpm install --frozen-lockfile"
							}
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.install.command",
					"pnpm install --frozen-lockfile",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.58.2",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteWithoutDevicesShouldNotCrash(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check without devices"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						playwright = {
							version = "1.56.1"
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.56.1",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					fmt.Sprintf("%d", len(playwrightCheckSuiteDefaultBrowsers)),
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteAutoDetectTransition(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		// Step 1: auto_detect = false with all explicit values.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check auto_detect transition"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						auto_detect = false

						steps = {
							test = {
								command = "npx playwright test"
							}
						}

						playwright = {
							version = "1.56.1"
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.56.1",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					"1",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.test.command",
					"npx playwright test",
				),
			),
		},
		// Step 2: Switch to auto_detect = true, keep explicit version but
		// remove devices and test command — those should be auto-detected.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check auto_detect transition"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						playwright = {
							version = "1.56.1"
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.56.1",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					fmt.Sprintf("%d", len(playwrightCheckSuiteDefaultBrowsers)),
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.test.command",
					playwrightCheckSuiteDefaultTestCommands["pnpm"],
				),
			),
		},
		// Step 3: Remove explicit version too — everything auto-detected.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check auto_detect transition"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.58.2",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					fmt.Sprintf("%d", len(playwrightCheckSuiteDefaultBrowsers)),
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.test.command",
					playwrightCheckSuiteDefaultTestCommands["pnpm"],
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteAutoDetectFalse(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check auto_detect false"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						auto_detect = false

						steps = {
							test = {
								command = "npx playwright test"
							}
						}

						playwright = {
							version = "1.56.1"
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.auto_detect",
					"false",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.version",
					"1.56.1",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.playwright.devices.#",
					"1",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.steps.test.command",
					"npx playwright test",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteAutoDetectFalseMissingVersion(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check auto_detect false missing version"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						auto_detect = false

						steps = {
							test = {
								command = "npx playwright test"
							}
						}

						playwright = {
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}
				}
			`,
			ExpectError: regexp.MustCompile(`"runtime.playwright.version" is required when "runtime.auto_detect" is false`),
		},
	})
}

// An explicitly empty devices set can't be planned as the default devices,
// so validation rejects it with or without auto-detection.
func TestAccPlaywrightCheckSuiteEmptyDevicesRejected(t *testing.T) {
	config := func(autoDetect bool) string {
		return playwrightCheckSuiteBase + fmt.Sprintf(`
			resource "checkly_playwright_check_suite" "test" {
				name                      = "PW Check empty devices"
				activated                 = true
				frequency                 = 720
				use_global_alert_settings = true
				locations                 = ["us-east-1"]

				bundle = {
					id       = checkly_playwright_code_bundle.test.id
					metadata = checkly_playwright_code_bundle.test.metadata
				}

				runtime = {
					auto_detect = %t

					steps = {
						test = {
							command = "npx playwright test"
						}
					}

					playwright = {
						version = "1.56.1"
						devices = []
					}
				}
			}
		`, autoDetect)
	}
	wantError := regexp.MustCompile(`runtime\.playwright\.devices\s+set\s+must\s+contain\s+at\s+least\s+1\s+elements`)

	accTestCase(t, []resource.TestStep{
		{Config: config(true), ExpectError: wantError},
		{Config: config(false), ExpectError: wantError},
	})
}

// With auto_detect = false and no devices configured, the suite gets the
// default devices, as with auto-detection, and plans no changes after the
// apply.
func TestAccPlaywrightCheckSuiteAutoDetectFalseDefaultDevices(t *testing.T) {
	config := playwrightCheckSuiteBase + `
		resource "checkly_playwright_check_suite" "test" {
			name                      = "PW Check auto_detect false default devices"
			activated                 = true
			frequency                 = 720
			use_global_alert_settings = true
			locations                 = ["us-east-1"]

			bundle = {
				id       = checkly_playwright_code_bundle.test.id
				metadata = checkly_playwright_code_bundle.test.metadata
			}

			runtime = {
				auto_detect = false

				steps = {
					test = {
						command = "npx playwright test"
					}
				}

				playwright = {
					version = "1.56.1"
				}
			}
		}
	`

	accTestCase(t, []resource.TestStep{
		{
			Config: config,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue(
					"checkly_playwright_check_suite.test",
					tfjsonpath.New("runtime").AtMapKey("playwright").AtMapKey("devices"),
					knownvalue.SetExact([]knownvalue.Check{
						knownvalue.ObjectExact(map[string]knownvalue.Check{"type": knownvalue.StringExact("chromium")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"type": knownvalue.StringExact("firefox")}),
						knownvalue.ObjectExact(map[string]knownvalue.Check{"type": knownvalue.StringExact("webkit")}),
					}),
				),
			},
		},
		{
			// The defaults resolve the same way on every plan.
			Config:   config,
			PlanOnly: true,
		},
	})
}

func TestAccPlaywrightCheckSuiteAutoDetectFalseMissingTestCommand(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check auto_detect false missing test command"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						auto_detect = false

						playwright = {
							version = "1.56.1"
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}
				}
			`,
			ExpectError: regexp.MustCompile(`"runtime.steps.test.command" is required when "runtime.auto_detect" is false`),
		},
	})
}

func TestAccPlaywrightCheckSuiteWorkingDirAutoDetect(t *testing.T) {
	monorepoBundle := `
		resource "checkly_playwright_code_bundle" "test" {
			prebuilt_archive = {
				file = "../../fixtures/playwright-project-monorepo-pnpm.tar.gz"
			}
		}
	`

	accTestCase(t, []resource.TestStep{
		// Step 1: Auto-detect working_dir from a monorepo archive.
		{
			Config: monorepoBundle + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check working dir auto"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					"packages/e2e",
				),
			),
		},
		// Step 2: Explicit working_dir overrides auto-detection.
		{
			Config: monorepoBundle + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check working dir auto"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						working_dir = "custom/dir"
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					"custom/dir",
				),
			),
		},
		// Step 3: Remove explicit working_dir — falls back to auto-detected.
		{
			Config: monorepoBundle + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check working dir auto"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					"packages/e2e",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteWorkingDirAutoDetectFlat(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		// Flat project — auto-detected working_dir should be ".".
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check working dir flat"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					".",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteWorkingDirEmptyStringRejected(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check working dir empty"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						working_dir = ""
					}
				}
			`,
			ExpectError: regexp.MustCompile(`must not be empty`),
		},
	})
}

func TestAccPlaywrightCheckSuiteWorkingDir(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		// Step 1: Set an explicit working directory.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check working dir"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						working_dir = "packages/e2e"
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					"packages/e2e",
				),
			),
		},
		// Step 2: Remove working_dir but keep the runtime attribute — falls back to auto-detect (".").
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check working dir"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					".",
				),
			),
		},
		// Step 3: Set it again so we can test removal via dropping the runtime attribute.
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check working dir"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						working_dir = "apps/web"
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					"apps/web",
				),
			),
		},
		// Step 4: Remove the entire runtime attribute — falls back to auto-detect (".").
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check working dir"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.working_dir",
					".",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteEnvironmentVariableRemoval(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check env var removal"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						steps = {
							install = {
								command = "pnpm i"
							}

							test = {
								command = "pnpm playwright test"
							}
						}

						playwright = {
							version = "1.56.1"
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}

					environment_variables = [
						{
							key   = "FOO"
							value = "bar"
						},
					]
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"environment_variables.#",
					"1",
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check env var removal"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						steps = {
							install = {
								command = "pnpm i"
							}

							test = {
								command = "pnpm playwright test"
							}
						}

						playwright = {
							version = "1.56.1"
							devices = [
								{
									type = "chromium"
								},
							]
						}
					}
				}
			`,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("checkly_playwright_check_suite.test", tfjsonpath.New("environment_variables"), emptyList),
			},
		},
	})
}

func TestAccPlaywrightCheckSuiteWithEngine(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with engine"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						engine = {
							name    = "node"
							version = "24"
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.engine.name",
					"node",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.engine.version",
					"24",
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with engine"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {
						engine = {
							name    = "bun"
							version = "1.3"
						}
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.engine.name",
					"bun",
				),
				resource.TestCheckResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.engine.version",
					"1.3",
				),
			),
		},
		{
			Config: playwrightCheckSuiteBase + `
				resource "checkly_playwright_check_suite" "test" {
					name                      = "PW Check with engine"
					activated                 = true
					frequency                 = 720
					use_global_alert_settings = true
					locations                 = ["us-east-1"]

					bundle = {
						id       = checkly_playwright_code_bundle.test.id
						metadata = checkly_playwright_code_bundle.test.metadata
					}

					runtime = {}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				// The engine attribute is null when no engine is configured
				// or detected from the code bundle.
				resource.TestCheckNoResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.engine.name",
				),
				resource.TestCheckNoResourceAttr(
					"checkly_playwright_check_suite.test",
					"runtime.engine.version",
				),
			),
		},
	})
}

func TestAccPlaywrightCheckSuiteEngineVersionValidation(t *testing.T) {
	config := func(name, version string) string {
		return playwrightCheckSuiteBase + fmt.Sprintf(`
			resource "checkly_playwright_check_suite" "test" {
				name                      = "PW Check engine validation"
				activated                 = true
				frequency                 = 720
				use_global_alert_settings = true
				locations                 = ["us-east-1"]

				bundle = {
					id       = checkly_playwright_code_bundle.test.id
					metadata = checkly_playwright_code_bundle.test.metadata
				}

				runtime = {
					engine = {
						name    = %q
						version = %q
					}
				}
			}
		`, name, version)
	}

	accTestCase(t, []resource.TestStep{
		// The provider sends any Node.js version. Checkly refuses one that it
		// does not support or that no available release satisfies, and its
		// message reaches the user unchanged.
		{
			Config:      config("node", "18"),
			ExpectError: regexp.MustCompile(`Node\.js\s+18\s+is\s+outside\s+the\s+versions\s+Checkly\s+supports`),
		},
		{
			Config:      config("node", "99"),
			ExpectError: regexp.MustCompile(`No\s+available\s+Node\.js\s+release\s+satisfies\s+99\.`),
		},
		{
			Config:      config("bun", "2.0"),
			ExpectError: regexp.MustCompile(`"runtime.engine.version" is not valid`),
		},
	})
}

// Checkly resolves the engine a check suite runs on at every create and
// update. The provider plans it as unknown on an update, so the engine a new
// write resolves never conflicts with the planned value.
func TestAccPlaywrightCheckSuiteResolvedEngine(t *testing.T) {
	config := func(description string) string {
		return playwrightCheckSuiteBase + fmt.Sprintf(`
			resource "checkly_playwright_check_suite" "node_range" {
				name        = "PW Check resolved engine, Node.js range"
				description = %[1]q
				activated   = false
				frequency   = 720
				locations   = ["us-east-1"]

				bundle = {
					id       = checkly_playwright_code_bundle.test.id
					metadata = checkly_playwright_code_bundle.test.metadata
				}

				runtime = {
					engine = {
						name    = "node"
						version = "^24"
					}
				}
			}

			resource "checkly_playwright_check_suite" "no_engine" {
				name        = "PW Check resolved engine, no engine"
				description = %[1]q
				activated   = false
				frequency   = 720
				locations   = ["us-east-1"]

				bundle = {
					id       = checkly_playwright_code_bundle.test.id
					metadata = checkly_playwright_code_bundle.test.metadata
				}
			}

			resource "checkly_playwright_check_suite" "bun" {
				name        = "PW Check resolved engine, Bun"
				description = %[1]q
				activated   = false
				frequency   = 720
				locations   = ["us-east-1"]

				bundle = {
					id       = checkly_playwright_code_bundle.test.id
					metadata = checkly_playwright_code_bundle.test.metadata
				}

				runtime = {
					engine = {
						name    = "bun"
						version = "1.3"
					}
				}
			}
		`, description)
	}

	resolvedEngine := tfjsonpath.New("runtime").AtMapKey("resolved_engine")
	stateChecks := []statecheck.StateCheck{
		statecheck.ExpectKnownValue("checkly_playwright_check_suite.node_range", tfjsonpath.New("runtime").AtMapKey("engine").AtMapKey("version"), knownvalue.StringExact("^24")),
		statecheck.ExpectKnownValue("checkly_playwright_check_suite.node_range", resolvedEngine, knownvalue.ObjectExact(map[string]knownvalue.Check{
			"name":    knownvalue.StringExact("node"),
			"version": knownvalue.StringRegexp(regexp.MustCompile(`^24\.\d+\.\d+$`)),
		})),
		// The engine of a check suite without one is Checkly's default
		// engine, whichever that is.
		statecheck.ExpectKnownValue("checkly_playwright_check_suite.no_engine", resolvedEngine.AtMapKey("name"), knownvalue.NotNull()),
		statecheck.ExpectKnownValue("checkly_playwright_check_suite.bun", resolvedEngine, knownvalue.ObjectExact(map[string]knownvalue.Check{
			"name":    knownvalue.StringExact("bun"),
			"version": knownvalue.Null(),
		})),
	}

	accTestCase(t, []resource.TestStep{
		{
			Config:            config("created"),
			ConfigStateChecks: stateChecks,
		},
		{
			Config: config("updated"),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("checkly_playwright_check_suite.node_range", plancheck.ResourceActionUpdate),
					plancheck.ExpectUnknownValue("checkly_playwright_check_suite.node_range", resolvedEngine),
					plancheck.ExpectUnknownValue("checkly_playwright_check_suite.no_engine", resolvedEngine),
					plancheck.ExpectUnknownValue("checkly_playwright_check_suite.bun", resolvedEngine),
				},
				PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				},
			},
			ConfigStateChecks: stateChecks,
		},
		{
			ResourceName:            "checkly_playwright_check_suite.node_range",
			ImportState:             true,
			ImportStateVerify:       true,
			ImportStateVerifyIgnore: []string{"bundle"},
		},
	})
}

// Leaving devices out resolves to the default devices whatever auto_detect
// is, and validation rejects an explicitly empty devices set.
func TestPlaywrightCheckSuiteResolveRuntimeDevices(t *testing.T) {
	ctx := context.Background()

	runtime := func(autoDetect bool, devices types.Set) types.Object {
		return types.ObjectValueMust(playwrightCheckSuiteRuntimeAttrTypes, map[string]attr.Value{
			"auto_detect": types.BoolValue(autoDetect),
			"working_dir": types.StringNull(),
			"steps": types.ObjectValueMust(playwrightCheckSuiteRuntimeStepsAttrTypes, map[string]attr.Value{
				"install": types.ObjectNull(playwrightCheckSuiteRuntimeCommandAttrTypes),
				"test": types.ObjectValueMust(playwrightCheckSuiteRuntimeCommandAttrTypes, map[string]attr.Value{
					"command": types.StringValue("npx playwright test"),
				}),
			}),
			"playwright": types.ObjectValueMust(playwrightCheckSuiteRuntimePlaywrightAttrTypes, map[string]attr.Value{
				"version": types.StringValue("1.56.1"),
				"devices": devices,
			}),
			"engine":          types.ObjectNull(playwrightCheckSuiteRuntimeEngineAttrTypes),
			"resolved_engine": types.ObjectNull(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes),
		})
	}

	var diags diag.Diagnostics
	defaults := playwrightCheckSuiteDeviceSet(ctx, playwrightCheckSuiteDefaultBrowsers, &diags)
	if diags.HasError() {
		t.Fatal(diags)
	}

	for _, autoDetect := range []bool{true, false} {
		t.Run(fmt.Sprintf("auto_detect=%v", autoDetect), func(t *testing.T) {
			var diags diag.Diagnostics
			got := playwrightCheckSuiteResolveRuntime(ctx, runtime(autoDetect, types.SetNull(playwrightCheckSuiteRuntimeDeviceElementType)), &PlaywrightCodeBundleMetadata{}, &diags)
			if diags.HasError() {
				t.Fatal(diags)
			}
			devices := got.Attributes()["playwright"].(types.Object).Attributes()["devices"]
			if !devices.Equal(defaults) {
				t.Errorf("devices = %s, want %s", devices, defaults)
			}
		})
	}

	// A devices value that was unknown during validation can still resolve
	// to an empty set; the resolver rejects it too.
	t.Run("empty in resolver", func(t *testing.T) {
		var diags diag.Diagnostics
		empty := types.SetValueMust(playwrightCheckSuiteRuntimeDeviceElementType, []attr.Value{})
		playwrightCheckSuiteResolveRuntime(ctx, runtime(false, empty), &PlaywrightCodeBundleMetadata{}, &diags)
		if !diags.HasError() {
			t.Error("resolving an empty devices set succeeded, want an error")
		}
	})

	t.Run("empty", func(t *testing.T) {
		var resp fwresource.SchemaResponse
		NewPlaywrightCheckSuiteResource().Schema(ctx, fwresource.SchemaRequest{}, &resp)
		runtimeAttr := resp.Schema.Attributes["runtime"].(schema.SingleNestedAttribute)
		playwrightAttr := runtimeAttr.Attributes["playwright"].(schema.SingleNestedAttribute)
		devicesAttr := playwrightAttr.Attributes["devices"].(schema.SetNestedAttribute)

		req := validator.SetRequest{
			Path:        path.Root("runtime").AtName("playwright").AtName("devices"),
			ConfigValue: types.SetValueMust(playwrightCheckSuiteRuntimeDeviceElementType, []attr.Value{}),
		}
		var vresp validator.SetResponse
		for _, v := range devicesAttr.Validators {
			v.ValidateSet(ctx, req, &vresp)
		}
		if !vresp.Diagnostics.HasError() {
			t.Error("expected a validation error for an empty devices set")
		}
	})
}

func TestAccPlaywrightCheckSuiteRuntimeValidation(t *testing.T) {
	config := func(runtime string) string {
		return playwrightCheckSuiteBase + fmt.Sprintf(`
			resource "checkly_playwright_check_suite" "test" {
				name      = "PW Check runtime validation"
				activated = false
				frequency = 720
				locations = ["us-east-1"]

				bundle = {
					id       = checkly_playwright_code_bundle.test.id
					metadata = checkly_playwright_code_bundle.test.metadata
				}

				runtime = %s
			}
		`, runtime)
	}

	accTestCase(t, []resource.TestStep{
		{
			Config:      config(`{ playwright = { devices = [{ type = "chrome-beta" }] } }`),
			ExpectError: regexp.MustCompile(`value must be one of`),
		},
		{
			Config:      config(`{ steps = { install = { command = "" } } }`),
			ExpectError: regexp.MustCompile(`runtime.steps.install.command string length must be at least 1`),
		},
		{
			Config:      config(`{ steps = { test = { command = "" } } }`),
			ExpectError: regexp.MustCompile(`runtime.steps.test.command string length must be at least 1`),
		},
	})
}

// runtime.engine.version takes any non-empty Node.js value, which Checkly
// resolves or refuses, while a Bun version must still be a version number.
func TestPlaywrightCheckSuiteEngineVersionValidators(t *testing.T) {
	ctx := context.Background()

	var schemaResp fwresource.SchemaResponse
	NewPlaywrightCheckSuiteResource().Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
	s := schemaResp.Schema
	engineAttr := s.Attributes["runtime"].(schema.SingleNestedAttribute).Attributes["engine"].(schema.SingleNestedAttribute)
	versionAttr := engineAttr.Attributes["version"].(schema.StringAttribute)
	enginePath := path.Root("runtime").AtName("engine")

	tests := []struct {
		engine, version string
		wantError       bool
	}{
		{"node", "^24.11.0", false},
		{"node", ">=22", false},
		{"node", "24.11.0", false},
		{"node", "24", false},
		{"node", "lts/*", false},
		{"node", "", true},
		{"bun", "1.3", false},
		{"bun", "1", false},
		{"bun", "^1.3", true},
		{"bun", "latest", true},
		{"bun", "", true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s %q", tt.engine, tt.version), func(t *testing.T) {
			plan := tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
			engine := types.ObjectValueMust(playwrightCheckSuiteRuntimeEngineAttrTypes, map[string]attr.Value{
				"name":    types.StringValue(tt.engine),
				"version": types.StringValue(tt.version),
			})
			if diags := plan.SetAttribute(ctx, enginePath, engine); diags.HasError() {
				t.Fatal(diags)
			}
			req := validator.StringRequest{
				Path:        enginePath.AtName("version"),
				ConfigValue: types.StringValue(tt.version),
				Config:      tfsdk.Config{Schema: s, Raw: plan.Raw},
			}
			var resp validator.StringResponse
			for _, v := range versionAttr.Validators {
				v.ValidateString(ctx, req, &resp)
			}
			if resp.Diagnostics.HasError() != tt.wantError {
				t.Errorf("validation errors = %v, want an error: %v", resp.Diagnostics, tt.wantError)
			}
		})
	}
}

// An explicit Node.js version plans exactly as configured, whatever Checkly
// will do with it, while the Bun rules still refuse a Bun version.
func TestPlaywrightCheckSuiteResolveRuntimeExplicitEngine(t *testing.T) {
	ctx := context.Background()
	metadata := &PlaywrightCodeBundleMetadata{PlaywrightVersion: "1.58.2", PackageManager: "npm", Engine: "node", EngineVersion: "22"}

	tests := []struct {
		engine, version string
		wantError       bool
	}{
		{"node", "18", false},
		{"node", "27", false},
		{"node", "^24", false},
		{"node", "24.11.0", false},
		{"bun", "1.3", false},
		{"bun", "2.0", true},
	}
	for _, tt := range tests {
		t.Run(tt.engine+" "+tt.version, func(t *testing.T) {
			runtime := types.ObjectValueMust(playwrightCheckSuiteRuntimeAttrTypes, map[string]attr.Value{
				"auto_detect": types.BoolValue(true),
				"working_dir": types.StringNull(),
				"steps":       types.ObjectNull(playwrightCheckSuiteRuntimeStepsAttrTypes),
				"playwright":  types.ObjectNull(playwrightCheckSuiteRuntimePlaywrightAttrTypes),
				"engine": types.ObjectValueMust(playwrightCheckSuiteRuntimeEngineAttrTypes, map[string]attr.Value{
					"name":    types.StringValue(tt.engine),
					"version": types.StringValue(tt.version),
				}),
				"resolved_engine": types.ObjectNull(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes),
			})
			var diags diag.Diagnostics
			got := playwrightCheckSuiteResolveRuntime(ctx, runtime, metadata, &diags)
			if diags.HasError() != tt.wantError {
				t.Fatalf("resolve errors = %v, want an error: %v", diags, tt.wantError)
			}
			if tt.wantError {
				return
			}
			engine := got.Attributes()["engine"].(types.Object).Attributes()
			if engine["name"] != types.StringValue(tt.engine) || engine["version"] != types.StringValue(tt.version) {
				t.Errorf("planned engine %v, want %s %s", engine, tt.engine, tt.version)
			}
		})
	}
}

// playwrightCheckSuiteTestRuntime builds a fully resolved runtime value with
// the given resolved_engine.
func playwrightCheckSuiteTestRuntime(resolvedEngine types.Object) types.Object {
	return types.ObjectValueMust(playwrightCheckSuiteRuntimeAttrTypes, map[string]attr.Value{
		"auto_detect": types.BoolValue(true),
		"working_dir": types.StringValue("e2e"),
		"steps": types.ObjectValueMust(playwrightCheckSuiteRuntimeStepsAttrTypes, map[string]attr.Value{
			"install": types.ObjectNull(playwrightCheckSuiteRuntimeCommandAttrTypes),
			"test": types.ObjectValueMust(playwrightCheckSuiteRuntimeCommandAttrTypes, map[string]attr.Value{
				"command": types.StringValue("npx playwright test"),
			}),
		}),
		"playwright": types.ObjectValueMust(playwrightCheckSuiteRuntimePlaywrightAttrTypes, map[string]attr.Value{
			"version": types.StringValue("1.56.1"),
			"devices": types.SetValueMust(playwrightCheckSuiteRuntimeDeviceElementType, []attr.Value{
				types.ObjectValueMust(playwrightCheckSuiteRuntimeDeviceAttrTypes, map[string]attr.Value{
					"type": types.StringValue("chromium"),
				}),
			}),
		}),
		"engine": types.ObjectValueMust(playwrightCheckSuiteRuntimeEngineAttrTypes, map[string]attr.Value{
			"name":    types.StringValue("node"),
			"version": types.StringValue("^24"),
		}),
		"resolved_engine": resolvedEngine,
	})
}

func playwrightCheckSuiteTestResolvedEngine(name, version types.String) types.Object {
	return types.ObjectValueMust(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes, map[string]attr.Value{
		"name":    name,
		"version": version,
	})
}

// runtime.resolved_engine follows the API response on create, update, read
// and import: the engine name and the Node.js release, a null release for
// Bun, and a null object when the API reports neither.
func TestPlaywrightCheckSuiteResolvedEngineFromAPI(t *testing.T) {
	ctx := context.Background()
	node := checkly.PlaywrightEngine("node")
	bun := checkly.PlaywrightEngine("bun")
	release := "24.11.1"

	tests := []struct {
		name    string
		engine  *checkly.PlaywrightEngine
		version *string
		want    types.Object
	}{
		{"node with a release", &node, &release, playwrightCheckSuiteTestResolvedEngine(types.StringValue("node"), types.StringValue(release))},
		{"node without a release", &node, nil, playwrightCheckSuiteTestResolvedEngine(types.StringValue("node"), types.StringNull())},
		{"bun", &bun, nil, playwrightCheckSuiteTestResolvedEngine(types.StringValue("bun"), types.StringNull())},
		{"not reported", nil, nil, types.ObjectNull(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes)},
	}
	for _, tt := range tests {
		check := &checkly.PlaywrightCheck{ID: "id", Name: "check", ResolvedEngine: tt.engine, ResolvedEngineVersion: tt.version}
		resolvedEngine := func(t *testing.T, runtime types.Object) types.Object {
			t.Helper()
			got, ok := runtime.Attributes()["resolved_engine"].(types.Object)
			if !ok {
				t.Fatalf("runtime %s has no resolved_engine object", runtime)
			}
			return got
		}

		t.Run(tt.name+"/create and update", func(t *testing.T) {
			model := PlaywrightCheckSuiteResourceModel{
				AlertSettings: types.ObjectNull(alertSettingsAttrTypes),
				Runtime:       playwrightCheckSuiteTestRuntime(types.ObjectUnknown(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes)),
			}
			var diags diag.Diagnostics
			playwrightCheckSuiteFinalizeState(ctx, &model, check, &diags)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if got := resolvedEngine(t, model.Runtime); !got.Equal(tt.want) {
				t.Errorf("resolved_engine = %s, want %s", got, tt.want)
			}
		})

		t.Run(tt.name+"/read and import", func(t *testing.T) {
			model := PlaywrightCheckSuiteResourceModel{
				AlertSettings:        types.ObjectNull(alertSettingsAttrTypes),
				Runtime:              playwrightCheckSuiteTestRuntime(playwrightCheckSuiteTestResolvedEngine(types.StringValue("node"), types.StringValue("22.0.0"))),
				EnvironmentVariables: types.ListNull(types.ObjectType{AttrTypes: environmentVariableAttrTypes}),
			}
			var diags diag.Diagnostics
			playwrightCheckSuiteToModel(ctx, check, &model, &diags)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if got := resolvedEngine(t, model.Runtime); !got.Equal(tt.want) {
				t.Errorf("resolved_engine = %s, want %s", got, tt.want)
			}
		})
	}
}

// After create and update, a runtime that was fully known at plan time keeps
// every planned value even where the API response differs, and only
// resolved_engine is taken from the response.
func TestPlaywrightCheckSuiteFinalizeStateKeepsPlannedRuntime(t *testing.T) {
	ctx := context.Background()
	node := checkly.PlaywrightEngine("node")
	release := "24.11.1"
	apiEngine := checkly.PlaywrightEngine("bun")
	apiEngineVersion := "1.3"
	apiWorkingDir := "other"
	apiTestCommand := "pnpm playwright test"
	apiPlaywrightVersion := "1.50.0"

	// A response whose runtime differs from the plan in every field shows
	// that none of them is rebuilt from it.
	check := &checkly.PlaywrightCheck{
		ID:                    "id",
		Name:                  "check",
		WorkingDir:            &apiWorkingDir,
		TestCommand:           &apiTestCommand,
		PlaywrightVersion:     &apiPlaywrightVersion,
		Browsers:              []string{"firefox"},
		Engine:                &apiEngine,
		EngineVersion:         &apiEngineVersion,
		ResolvedEngine:        &node,
		ResolvedEngineVersion: &release,
	}

	// Create and Update both finalize the planned model this way.
	model := PlaywrightCheckSuiteResourceModel{
		ID:            types.StringValue("id"),
		AlertSettings: types.ObjectNull(alertSettingsAttrTypes),
		Runtime:       playwrightCheckSuiteTestRuntime(types.ObjectUnknown(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes)),
	}
	var diags diag.Diagnostics
	playwrightCheckSuiteFinalizeState(ctx, &model, check, &diags)
	if diags.HasError() {
		t.Fatal(diags)
	}
	want := playwrightCheckSuiteTestRuntime(playwrightCheckSuiteTestResolvedEngine(types.StringValue("node"), types.StringValue(release)))
	if !model.Runtime.Equal(want) {
		t.Errorf("runtime = %s, want %s", model.Runtime, want)
	}
}

// A runtime that is unknown at plan time is rebuilt from the API response,
// resolved_engine included.
func TestPlaywrightCheckSuiteFinalizeStateUnknownRuntime(t *testing.T) {
	ctx := context.Background()
	node := checkly.PlaywrightEngine("node")
	release := "24.11.1"
	testCommand := "npx playwright test"
	playwrightVersion := "1.56.1"

	check := &checkly.PlaywrightCheck{
		ID:                    "id",
		Name:                  "check",
		TestCommand:           &testCommand,
		PlaywrightVersion:     &playwrightVersion,
		Browsers:              []string{"chromium"},
		ResolvedEngine:        &node,
		ResolvedEngineVersion: &release,
	}
	model := PlaywrightCheckSuiteResourceModel{
		AlertSettings: types.ObjectNull(alertSettingsAttrTypes),
		Runtime:       types.ObjectUnknown(playwrightCheckSuiteRuntimeAttrTypes),
	}
	var diags diag.Diagnostics
	playwrightCheckSuiteFinalizeState(ctx, &model, check, &diags)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if valueContainsUnknown(ctx, model.Runtime) {
		t.Fatalf("runtime %s still contains unknown values", model.Runtime)
	}
	want := playwrightCheckSuiteTestResolvedEngine(types.StringValue("node"), types.StringValue(release))
	if got := model.Runtime.Attributes()["resolved_engine"]; !got.Equal(want) {
		t.Errorf("resolved_engine = %s, want %s", got, want)
	}
}

// playwrightCheckSuitePlan returns a plan of checkly_playwright_check_suite
// that is prior with the given attributes set. A nil prior starts from a null
// value, which is also the state of a resource that doesn't exist yet.
func playwrightCheckSuitePlan(t *testing.T, prior *tfsdk.Plan, attributes map[string]attr.Value) tfsdk.Plan {
	t.Helper()
	ctx := context.Background()

	var plan tfsdk.Plan
	if prior != nil {
		plan = *prior
	} else {
		var schemaResp fwresource.SchemaResponse
		NewPlaywrightCheckSuiteResource().Schema(ctx, fwresource.SchemaRequest{}, &schemaResp)
		s := schemaResp.Schema
		plan = tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	}

	for name, value := range attributes {
		if diags := plan.SetAttribute(ctx, path.Root(name), value); diags.HasError() {
			t.Fatal(diags)
		}
	}
	return plan
}

// runPlaywrightCheckSuiteModifyPlan runs the resource's ModifyPlan with the
// given stored state and plan, and returns the resulting plan.
func runPlaywrightCheckSuiteModifyPlan(t *testing.T, state, plan tfsdk.Plan) tfsdk.Plan {
	t.Helper()
	req := fwresource.ModifyPlanRequest{
		State: tfsdk.State{Schema: state.Schema, Raw: state.Raw},
		Plan:  plan,
	}
	resp := fwresource.ModifyPlanResponse{Plan: req.Plan}
	(&PlaywrightCheckSuiteResource{}).ModifyPlan(context.Background(), req, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.Plan
}

// A plan that changes nothing keeps the stored resolved_engine, while an
// update plans it as unknown: Checkly resolves the engine again on every
// write.
func TestPlaywrightCheckSuiteModifyPlanResolvedEngine(t *testing.T) {
	ctx := context.Background()

	storedEngine := playwrightCheckSuiteTestResolvedEngine(types.StringValue("node"), types.StringValue("24.11.1"))
	unknownEngine := types.ObjectUnknown(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes)
	unknownRuntime := types.ObjectUnknown(playwrightCheckSuiteRuntimeAttrTypes)
	null := playwrightCheckSuitePlan(t, nil, nil)
	stored := playwrightCheckSuitePlan(t, &null, map[string]attr.Value{
		"id":      types.StringValue("id"),
		"name":    types.StringValue("check"),
		"runtime": playwrightCheckSuiteTestRuntime(storedEngine),
	})
	storedNullEngine := playwrightCheckSuitePlan(t, &stored, map[string]attr.Value{
		"runtime": playwrightCheckSuiteTestRuntime(types.ObjectNull(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes)),
	})

	tests := []struct {
		name  string
		state tfsdk.Plan
		plan  tfsdk.Plan
		want  types.Object
	}{
		{
			name:  "no other change",
			state: stored,
			plan:  playwrightCheckSuitePlan(t, &stored, map[string]attr.Value{"runtime": playwrightCheckSuiteTestRuntime(unknownEngine)}),
			want:  playwrightCheckSuiteTestRuntime(storedEngine),
		},
		{
			name:  "no other change with a null resolved engine",
			state: storedNullEngine,
			plan:  playwrightCheckSuitePlan(t, &storedNullEngine, map[string]attr.Value{"runtime": playwrightCheckSuiteTestRuntime(unknownEngine)}),
			want:  playwrightCheckSuiteTestRuntime(types.ObjectNull(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes)),
		},
		{
			name:  "an update",
			state: stored,
			plan:  playwrightCheckSuitePlan(t, &stored, map[string]attr.Value{"name": types.StringValue("renamed"), "runtime": playwrightCheckSuiteTestRuntime(unknownEngine)}),
			want:  playwrightCheckSuiteTestRuntime(unknownEngine),
		},
		{
			// The framework leaves the stored engine known when Terraform
			// proposes the prior state and a plan modifier adds the update.
			name:  "an update that a plan modifier adds",
			state: stored,
			plan:  playwrightCheckSuitePlan(t, &stored, map[string]attr.Value{"name": types.StringValue("renamed")}),
			want:  playwrightCheckSuiteTestRuntime(unknownEngine),
		},
		{
			name:  "a create",
			state: null,
			plan:  playwrightCheckSuitePlan(t, &null, map[string]attr.Value{"name": types.StringValue("check"), "runtime": playwrightCheckSuiteTestRuntime(unknownEngine)}),
			want:  playwrightCheckSuiteTestRuntime(unknownEngine),
		},
		{
			// A runtime that the code bundle metadata can't resolve at plan
			// time is rebuilt from the API response as a whole.
			name:  "an unknown runtime",
			state: stored,
			plan:  playwrightCheckSuitePlan(t, &stored, map[string]attr.Value{"runtime": unknownRuntime}),
			want:  unknownRuntime,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := runPlaywrightCheckSuiteModifyPlan(t, tt.state, tt.plan)
			var got types.Object
			if diags := plan.GetAttribute(ctx, path.Root("runtime"), &got); diags.HasError() {
				t.Fatal(diags)
			}
			if !got.Equal(tt.want) {
				t.Errorf("planned runtime %s, want %s", got, tt.want)
			}
		})
	}
}

// On a plan that changes nothing, the runtime plan modifier plans
// resolved_engine as unknown and ModifyPlan restores the stored value, so the
// resulting plan equals the stored state.
func TestPlaywrightCheckSuiteRuntimePlanModifierThenModifyPlanNoOp(t *testing.T) {
	ctx := context.Background()

	metadata := (&PlaywrightCodeBundleMetadata{
		Version:           1,
		PlaywrightVersion: "1.56.1",
		PackageManager:    "npm",
		Engine:            "node",
		EngineVersion:     "24",
	}).EncodeToString()
	bundle := types.ObjectValueMust(playwrightCheckSuiteBundleAttrTypes, map[string]attr.Value{
		"id":       types.StringValue("YnVuZGxl"),
		"metadata": types.StringValue(metadata),
	})
	storedEngine := playwrightCheckSuiteTestResolvedEngine(types.StringValue("node"), types.StringValue("24.11.1"))

	nullRuntime := types.ObjectNull(playwrightCheckSuiteRuntimeAttrTypes)
	configuredEngine := types.ObjectValueMust(playwrightCheckSuiteRuntimeAttrTypes, map[string]attr.Value{
		"auto_detect": types.BoolNull(),
		"working_dir": types.StringNull(),
		"steps":       types.ObjectNull(playwrightCheckSuiteRuntimeStepsAttrTypes),
		"playwright":  types.ObjectNull(playwrightCheckSuiteRuntimePlaywrightAttrTypes),
		"engine": types.ObjectValueMust(playwrightCheckSuiteRuntimeEngineAttrTypes, map[string]attr.Value{
			"name":    types.StringValue("node"),
			"version": types.StringValue("^24"),
		}),
		"resolved_engine": types.ObjectNull(playwrightCheckSuiteRuntimeResolvedEngineAttrTypes),
	})

	tests := []struct {
		name   string
		config types.Object
	}{
		{"runtime not configured", nullRuntime},
		{"engine configured", configuredEngine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := playwrightCheckSuitePlan(t, nil, map[string]attr.Value{
				"id":     types.StringValue("id"),
				"name":   types.StringValue("check"),
				"bundle": bundle,
			})

			// runPlanModifier runs the runtime plan modifier the way the
			// framework does for the given prior runtime.
			runPlanModifier := func(plan tfsdk.Plan, prior types.Object) types.Object {
				t.Helper()
				req := planmodifier.ObjectRequest{
					Path:        path.Root("runtime"),
					Plan:        plan,
					ConfigValue: tt.config,
					PlanValue:   prior,
					StateValue:  prior,
				}
				resp := planmodifier.ObjectResponse{PlanValue: prior}
				playwrightCheckSuiteRuntimePlanModifier{}.PlanModifyObject(ctx, req, &resp)
				if resp.Diagnostics.HasError() {
					t.Fatal(resp.Diagnostics)
				}
				return resp.PlanValue
			}

			// The stored state is what an earlier apply wrote: the resolved
			// runtime with the engine the API reported.
			storedAttributes := runPlanModifier(base, nullRuntime).Attributes()
			storedAttributes["resolved_engine"] = storedEngine
			storedRuntime := types.ObjectValueMust(playwrightCheckSuiteRuntimeAttrTypes, storedAttributes)
			state := playwrightCheckSuitePlan(t, &base, map[string]attr.Value{"runtime": storedRuntime})

			planned := runPlanModifier(state, storedRuntime)
			if got := planned.Attributes()["resolved_engine"]; !got.IsUnknown() {
				t.Fatalf("runtime plan modifier planned resolved_engine %s, want unknown", got)
			}

			plan := runPlaywrightCheckSuiteModifyPlan(t, state, playwrightCheckSuitePlan(t, &state, map[string]attr.Value{"runtime": planned}))

			var got types.Object
			if diags := plan.GetAttribute(ctx, path.Root("runtime").AtName("resolved_engine"), &got); diags.HasError() {
				t.Fatal(diags)
			}
			if !got.Equal(storedEngine) {
				t.Errorf("planned resolved_engine %s, want the stored %s", got, storedEngine)
			}
			if !plan.Raw.Equal(state.Raw) {
				t.Errorf("planned %s, want the stored state %s", plan.Raw, state.Raw)
			}
		})
	}
}
