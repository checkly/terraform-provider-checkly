package provider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/checkly/checkly-go-sdk/v2"
)

// lastReleaseProviderVersion is the provider release that the release
// upgrade tests apply before planning with this provider. The Build & Test
// workflow reads this line to fill a provider mirror, so keep the line's
// format.
const lastReleaseProviderVersion = "2.1.0"

// sslMonitorReleaseUpgradeCase is an SSL monitor configuration applied with
// the last release and then with this provider.
type sslMonitorReleaseUpgradeCase struct {
	// clientCertificate is the request.client_certificate line, if any.
	clientCertificate string
	withCertificate   bool
	// skipImport skips the import step, for a configuration that an import
	// can't match.
	skipImport bool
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
// monitors with the last release, which stores an unset mode as no mode,
// then plans them with this provider, which sends "auto" for it. The first
// plan must be empty, an unrelated update must store "auto" and re-plan
// clean, and an import with the same configuration must plan no changes.
func TestAccUpgradeSSLMonitorClientCertificateFromLastRelease(t *testing.T) {
	t.Setenv(resource.EnvTfAccProviderNamespace, "checkly")

	cases := map[string]sslMonitorReleaseUpgradeCase{
		"omitted":         {},
		"empty":           {clientCertificate: "client_certificate = {}"},
		"id without mode": {clientCertificate: "client_certificate = { client_certificate_id = checkly_client_certificate.test.id }", withCertificate: true},
		"account-default": {clientCertificate: `client_certificate = { mode = "account_default" }`},
		// An import has no prior mode, so it reads "auto" as
		// "account_default", the default.
		"auto": {clientCertificate: `client_certificate = { mode = "auto" }`, skipImport: true},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			const address = "checkly_ssl_monitor.test"
			slug := strings.ReplaceAll(name, " ", "-")

			var id string
			captureID := func(s *terraform.State) error {
				id = s.RootModule().Resources[address].Primary.ID
				return nil
			}
			checkAPIMode := func(want checkly.SSLClientCertificateMode) resource.TestCheckFunc {
				return func(*terraform.State) error {
					monitor, err := testAccClient().GetSSLMonitor(context.Background(), id)
					if err != nil {
						return err
					}
					if got := monitor.Request.SSLConfig.ClientCertificateMode; got != want {
						return fmt.Errorf("API mode = %q, want %q", got, want)
					}
					return nil
				}
			}

			released := c.config(slug, "before")
			updated := c.config(slug, "after")

			steps := []resource.TestStep{
				{
					ExternalProviders: map[string]resource.ExternalProvider{
						"checkly": {
							Source:            "checkly/checkly",
							VersionConstraint: lastReleaseProviderVersion,
						},
					},
					Config: released,
					Check:  captureID,
				},
				upgradeStep(released, "", ""),
				upgradeStep(updated, address, `description: "before" -> "after"`),
				{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					Config:                   updated,
					Check:                    checkAPIMode(checkly.SSLClientCertificateModeAuto),
				},
				{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					Config:                   updated,
					PlanOnly:                 true,
					ExpectNonEmptyPlan:       false,
				},
			}
			if !c.skipImport {
				steps = append(steps, resource.TestStep{
					ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
					Config:                   updated,
					ResourceName:             address,
					ImportState:              true,
					ImportStateKind:          resource.ImportBlockWithID,
				})
			}

			accTest(t, resource.TestCase{
				PreCheck: func() {
					testAccPreCheck(t)
				},
				Steps: steps,
			})
		})
	}
}
