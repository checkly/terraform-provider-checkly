package provider

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/checkly/checkly-go-sdk/v2"
)

// noStoredSSLClientCertificateModeProviderVersion is the last provider
// release that sends no client certificate mode for "account_default", so
// that the API stores none. Keep it at that release: a later release stores
// "auto", and the upgrade test would no longer cover a monitor without a
// stored mode. The Build & Test workflow reads this line to fill a provider
// mirror, and CI installs registry.terraform.io/checkly/checkly only from
// that mirror, so keep the line's format and don't test against other
// releases without adding them to the mirror.
const noStoredSSLClientCertificateModeProviderVersion = "2.1.0"

// sslMonitorReleaseUpgradeCase is an SSL monitor configuration applied with
// the last release and then with this provider.
type sslMonitorReleaseUpgradeCase struct {
	// clientCertificate is the request.client_certificate line, if any.
	clientCertificate string
	withCertificate   bool
	// releasedMode is the mode that the API stores after the apply with the
	// earlier release.
	releasedMode checkly.SSLClientCertificateMode
	// importPlansUpdate is set for a configuration that an import plans an
	// in-place update for.
	importPlansUpdate bool
}

func (c sslMonitorReleaseUpgradeCase) config(name, description string) string {
	config := fmt.Sprintf(`
resource "checkly_ssl_monitor" "test" {
  name        = "tf-upgrade-%s-ssl-%s"
  description = %q
  activated   = true
  frequency   = 60
  locations   = ["us-east-1"]

  request = {
    hostname = "api.checklyhq.com"
    %s
  }
}
`, upgradeRunID, name, description, c.clientCertificate)
	if c.withCertificate {
		config += strings.ReplaceAll(upgradeCertificate, "{{id}}", upgradeRunID+"-ssl-"+name)
	}
	return config
}

// TestAccUpgradeSSLMonitorClientCertificateFromLastRelease applies SSL
// monitors with a release that stores an unset mode as no mode, then plans
// them with this provider, which sends "auto" for it. The first plan must be
// empty, an unrelated update must store "auto" and re-plan clean, and an
// import with the same configuration must plan no changes, except with an
// explicit "auto", for which it plans an update to "auto" that changes
// nothing in Checkly.
func TestAccUpgradeSSLMonitorClientCertificateFromLastRelease(t *testing.T) {
	t.Setenv(resource.EnvTfAccProviderNamespace, "checkly")

	cases := map[string]sslMonitorReleaseUpgradeCase{
		"omitted":         {},
		"empty":           {clientCertificate: "client_certificate = {}"},
		"id without mode": {clientCertificate: "client_certificate = { client_certificate_id = checkly_client_certificate.test.id }", withCertificate: true},
		"account-default": {clientCertificate: `client_certificate = { mode = "account_default" }`},
		// An import has no prior mode, so it reads "auto" as
		// "account_default", the default.
		"auto": {clientCertificate: `client_certificate = { mode = "auto" }`, releasedMode: checkly.SSLClientCertificateModeAuto, importPlansUpdate: true},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			const address = "checkly_ssl_monitor.test"
			slug := strings.ReplaceAll(name, " ", "-")

			released := c.config(slug, "before")
			updated := c.config(slug, "after")

			steps := []resource.TestStep{
				{
					ExternalProviders: map[string]resource.ExternalProvider{
						"checkly": {
							Source:            "checkly/checkly",
							VersionConstraint: noStoredSSLClientCertificateModeProviderVersion,
						},
					},
					Config: released,
					Check:  sslMonitorCheckAPIClientCertificateMode(address, c.releasedMode),
				},
				upgradeStep(released, "", ""),
				withCheck(upgradeStep(updated, address, `description: "before" -> "after"`), sslMonitorCheckAPIClientCertificateMode(address, checkly.SSLClientCertificateModeAuto)),
				{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					Config:                   updated,
					PlanOnly:                 true,
					ExpectNonEmptyPlan:       false,
				},
			}
			importStep := resource.TestStep{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				// The import block config names no provider source unless
				// the config does, as the provider is set on the step rather
				// than the test case.
				Config:          checklyRequiredProvider + updated,
				ResourceName:    address,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
			}
			if c.importPlansUpdate {
				importStep.ExpectNonEmptyPlan = true
				importStep.ImportPlanChecks = resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
						expectOnlyChange{address: address, path: "request.client_certificate.mode", before: "account_default", after: "auto"},
					},
				}
			}
			steps = append(steps, importStep)

			accTest(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
				},
				Steps: steps,
			})
		})
	}
}

// withCheck returns step with check run after its own Check.
func withCheck(step resource.TestStep, check resource.TestCheckFunc) resource.TestStep {
	step.Check = resource.ComposeTestCheckFunc(step.Check, check)
	return step
}

const checklyRequiredProvider = `
terraform {
  required_providers {
    checkly = {
      source = "checkly/checkly"
    }
  }
}
`

// expectOnlyChange is a plan check that fails unless the planned change of
// the resource at address changes only the attribute at path, from before
// to after, with nothing unknown.
type expectOnlyChange struct {
	address       string
	path          string
	before, after any
}

func (c expectOnlyChange) CheckPlan(_ context.Context, req plancheck.CheckPlanRequest, resp *plancheck.CheckPlanResponse) {
	for _, rc := range req.Plan.ResourceChanges {
		if rc.Address != c.address || rc.Change == nil {
			continue
		}
		if containsTrue(rc.Change.AfterUnknown) {
			resp.Error = fmt.Errorf("%s: expected no unknown values, got %s", c.address, planValueJSON(rc.Change.AfterUnknown))
			return
		}
		changes := map[string][2]any{}
		collectLeafChanges("", rc.Change.Before, rc.Change.After, changes)
		want := map[string][2]any{c.path: {c.before, c.after}}
		if !reflect.DeepEqual(changes, want) {
			resp.Error = fmt.Errorf("%s: expected only %s to change from %q to %q, got %v", c.address, c.path, c.before, c.after, changes)
		}
		return
	}
	resp.Error = fmt.Errorf("%s: no planned change", c.address)
}

// collectLeafChanges adds to changes every value that differs between
// before and after, keyed by its dotted path below prefix.
func collectLeafChanges(prefix string, before, after any, changes map[string][2]any) {
	beforeMap, beforeIsMap := before.(map[string]any)
	afterMap, afterIsMap := after.(map[string]any)
	if !beforeIsMap || !afterIsMap {
		if !reflect.DeepEqual(before, after) {
			changes[prefix] = [2]any{before, after}
		}
		return
	}
	keys := map[string]bool{}
	for key := range beforeMap {
		keys[key] = true
	}
	for key := range afterMap {
		keys[key] = true
	}
	for key := range keys {
		path := key
		if prefix != "" {
			path = prefix + "." + key
		}
		collectLeafChanges(path, beforeMap[key], afterMap[key], changes)
	}
}
