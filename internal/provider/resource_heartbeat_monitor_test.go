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
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAccHeartbeatMonitorRequiredFields(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`The argument "name" is required, but no definition was found.`),
		},
	})
}

// activated takes the Checkly API default when omitted.
func TestAccHeartbeatMonitorDefaultActivated(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_heartbeat_monitor" "test" {
					name = "Heartbeat Monitor Defaults"
					heartbeat = {
						period      = 5
						period_unit = "days"
						grace       = 0
						grace_unit  = "seconds"
					}
				}
			`,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("checkly_heartbeat_monitor.test", tfjsonpath.New("activated"), knownvalue.Bool(true)),
			},
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				},
			},
		},
	})
}

func TestAccHeartbeatMonitorInvalidInputs(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {
		name                      = 1
		activated                 = "invalid"
		use_global_alert_settings = "invalid"
	}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`Inappropriate value for attribute "activated"`),
		},
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`Inappropriate value for attribute "use_global_alert_settings"`),
		},
	})
}

func TestAccHeartbeatMonitorMissingHeartbeat(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {
		activated = true
		name = "heartbeat monitor"
	}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`The argument "heartbeat" is required, but no definition was found.`),
		},
	})
}

func TestAccHeartbeatMonitorMissingHeartbeatFields(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {
		activated = true
		name = "heartbeat monitor"
		heartbeat = {

		}
	}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`attributes "grace" and\s+"grace_unit" are required`),
		},
	})
}

func TestAccHeartbeatMonitorPeriodTooBig(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {
		activated = true
		name = "heartbeat monitor"
		heartbeat = {
			period = 366
			period_unit = "days"
			grace = 0
			grace_unit = "seconds"
		}
	}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`period must be between 30 seconds and 365 days`),
		},
	})
}

func TestAccHeartbeatMonitorPeriodTooSmall(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {
		activated = true
		name = "heartbeat monitor"
		heartbeat = {
			period = 5
			period_unit = "seconds"
			grace = 0
			grace_unit = "seconds"
		}
	}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`period must be between 30 seconds and 365 days`),
		},
	})
}

func TestAccHeartbeatMonitorGraceTooBig(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {
		activated = true
		name = "heartbeat monitor"
		heartbeat = {
			period = 5
			period_unit = "days"
			grace = 366
			grace_unit = "days"
		}
	}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`grace must be less than 365 days`),
		},
	})
}

func TestAccHeartbeatMonitorInvalidPeriodUnit(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {
		activated = true
		name = "heartbeat monitor"
		heartbeat = {
			period = 5
			period_unit = "lightyear"
			grace = 0
			grace_unit = "seconds"
		}
	}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`Attribute heartbeat\.period_unit value must be one of`),
		},
	})
}

func TestAccHeartbeatMonitorInvalidGraceUnit(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {
		activated = true
		name = "heartbeat monitor"
		heartbeat = {
			period = 5
			period_unit = "days"
			grace = 0
			grace_unit = "lightyear"
		}
	}`
	accTestCase(t, []resource.TestStep{
		{
			Config:      config,
			ExpectError: regexp.MustCompile(`Attribute heartbeat\.grace_unit value must be one of`),
		},
	})
}

func TestAccHeartbeatMonitorCreate(t *testing.T) {
	config := `resource "checkly_heartbeat_monitor" "test" {
		activated = true
		name = "heartbeat monitor"
		description = "Heartbeat monitor description"
		heartbeat = {
			period = 5
			period_unit = "days"
			grace = 0
			grace_unit = "seconds"
		}
	}`
	accTestCase(t, []resource.TestStep{
		{
			Config: config,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"name",
					"heartbeat monitor",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"description",
					"Heartbeat monitor description",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"heartbeat.period",
					"5",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"heartbeat.period_unit",
					"days",
				),
				resource.TestCheckResourceAttrSet(
					"checkly_heartbeat_monitor.test",
					"heartbeat.ping_token",
				),
			),
		},
		{
			ResourceName:      "checkly_heartbeat_monitor.test",
			ImportState:       true,
			ImportStateVerify: true,
		},
	})
}

func TestAccHeartbeatMonitorScheduleConflicts(t *testing.T) {
	monitor := func(heartbeat string) string {
		return `resource "checkly_heartbeat_monitor" "test" {
			activated = true
			name = "heartbeat monitor"
			heartbeat = {
				` + heartbeat + `
				grace_unit = "minutes"
			}
		}`
	}
	accTestCase(t, []resource.TestStep{
		{
			Config:      monitor(`grace = 5`),
			ExpectError: regexp.MustCompile(`A heartbeat needs either period and period_unit, or a cron expression.`),
		},
		{
			Config: monitor(`
				period = 1
				period_unit = "days"
				expression = "0 15 * * 1-5"
				grace = 5`),
			ExpectError: regexp.MustCompile(`Attribute "heartbeat.period" cannot be specified when "heartbeat.expression"\s+is specified`),
		},
		{
			Config: monitor(`
				period = 1
				grace = 5`),
			ExpectError: regexp.MustCompile(`(?s)Attribute "heartbeat.period_unit" must be specified when "heartbeat.period"\s+is specified`),
		},
		{
			Config: monitor(`
				period = 1
				period_unit = "days"
				timezone = "Europe/Berlin"
				grace = 5`),
			ExpectError: regexp.MustCompile(`(?s)Attribute "heartbeat.expression" must be specified when "heartbeat.timezone"\s+is specified`),
		},
		{
			Config: monitor(`
				expression = "0 15 * * 1-5"
				grace = 0`),
			ExpectError: regexp.MustCompile(`A heartbeat with a cron expression needs a grace greater than 0.`),
		},
		{
			Config: monitor(`
				expression = "0 9 1 * 1"
				grace = 5`),
			ExpectError: regexp.MustCompile(`(?s)restricts the day of month or the day of week, not both`),
		},
	})
}

func TestAccHeartbeatMonitorCronSchedule(t *testing.T) {
	monitor := func(heartbeat string) string {
		return `resource "checkly_heartbeat_monitor" "test" {
			activated = false
			name = "cron heartbeat monitor"
			heartbeat = {
				` + heartbeat + `
			}
		}`
	}
	const r = "checkly_heartbeat_monitor.test"
	accTestCase(t, []resource.TestStep{
		{
			// The API stores the expression with single spaces and the time
			// zone in canonical case; the harness's follow-up plan proves the
			// configured forms stay without a diff.
			Config: monitor(`
				expression = "0  15 * * 1-5"
				timezone = "europe/berlin"
				grace = 30
				grace_unit = "minutes"`),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(r, "heartbeat.expression", "0  15 * * 1-5"),
				resource.TestCheckResourceAttr(r, "heartbeat.timezone", "europe/berlin"),
				resource.TestCheckNoResourceAttr(r, "heartbeat.period"),
				resource.TestCheckNoResourceAttr(r, "heartbeat.period_unit"),
			),
		},
		{
			// An import stores the API's forms.
			ResourceName:            r,
			ImportState:             true,
			ImportStateVerify:       true,
			ImportStateVerifyIgnore: []string{"heartbeat.expression", "heartbeat.timezone"},
			ImportStateCheck: func(states []*terraform.InstanceState) error {
				attrs := states[0].Attributes
				if attrs["heartbeat.expression"] != "0 15 * * 1-5" || attrs["heartbeat.timezone"] != "Europe/Berlin" {
					return fmt.Errorf("imported expression %q and timezone %q", attrs["heartbeat.expression"], attrs["heartbeat.timezone"])
				}
				return nil
			},
		},
		{
			Config: monitor(`
				period = 1
				period_unit = "days"
				grace = 1
				grace_unit = "hours"`),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(r, plancheck.ResourceActionUpdate)},
			},
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(r, "heartbeat.period", "1"),
				resource.TestCheckResourceAttr(r, "heartbeat.period_unit", "days"),
				resource.TestCheckNoResourceAttr(r, "heartbeat.expression"),
				resource.TestCheckNoResourceAttr(r, "heartbeat.timezone"),
			),
		},
		{
			// Without a time zone the expression is read in UTC.
			Config: monitor(`
				expression = "*/15 * * * *"
				grace = 5
				grace_unit = "minutes"`),
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(r, plancheck.ResourceActionUpdate)},
			},
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(r, "heartbeat.expression", "*/15 * * * *"),
				resource.TestCheckNoResourceAttr(r, "heartbeat.timezone"),
				resource.TestCheckNoResourceAttr(r, "heartbeat.period"),
			),
		},
		{
			// A cron heartbeat in UTC imports without a time zone, like the
			// configuration that left it out.
			ResourceName:      r,
			ImportState:       true,
			ImportStateVerify: true,
		},
	})
}

func TestAccHeartbeatMonitorDescriptionRemoval(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `resource "checkly_heartbeat_monitor" "test" {
				activated = true
				name = "heartbeat monitor"
				description = "Heartbeat monitor description"
				heartbeat = {
					period = 5
					period_unit = "days"
					grace = 0
					grace_unit = "seconds"
				}
			}`,
			Check: resource.TestCheckResourceAttr(
				"checkly_heartbeat_monitor.test",
				"description",
				"Heartbeat monitor description",
			),
		},
		{
			Config: `resource "checkly_heartbeat_monitor" "test" {
				activated = true
				name = "heartbeat monitor"
				heartbeat = {
					period = 5
					period_unit = "days"
					grace = 0
					grace_unit = "seconds"
				}
			}`,
			Check: resource.TestCheckResourceAttr(
				"checkly_heartbeat_monitor.test",
				"description",
				"",
			),
		},
	})
}

func TestAccHeartbeatMonitorWithTriggerIncident(t *testing.T) {
	heartbeatMonitorWithTriggerIncident := `
resource "checkly_status_page_service" "test_heartbeat_service" {
	name = "Heartbeat Test Service"
}

resource "checkly_heartbeat_monitor" "test_trigger_incident" {
	name      = "Heartbeat Monitor with Trigger Incident"
	activated = true

	heartbeat = {
		period      = 10
		period_unit = "minutes"
		grace       = 5
		grace_unit  = "minutes"
	}

	trigger_incident = {
		service_id         = checkly_status_page_service.test_heartbeat_service.id
		severity           = "MEDIUM"
		name               = "Heartbeat Monitor Failure"
		description        = "The heartbeat monitor has not received a ping within the grace period"
		notify_subscribers = true
	}

	use_global_alert_settings = true
}
`
	accTestCase(t, []resource.TestStep{
		{
			Config: heartbeatMonitorWithTriggerIncident,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test_trigger_incident",
					"name",
					"Heartbeat Monitor with Trigger Incident",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test_trigger_incident",
					"activated",
					"true",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test_trigger_incident",
					"trigger_incident.severity",
					"MEDIUM",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test_trigger_incident",
					"trigger_incident.name",
					"Heartbeat Monitor Failure",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test_trigger_incident",
					"trigger_incident.description",
					"The heartbeat monitor has not received a ping within the grace period",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test_trigger_incident",
					"trigger_incident.notify_subscribers",
					"true",
				),
			),
		},
	})
}

// The Checkly PUT endpoints are PATCH-style and have a history of silently
// keeping properties that are omitted from update payloads. The unset sweep
// tests below set every feasibly testable optional property to a non-default
// value and then remove it from the configuration, verifying that the server
// actually clears (or resets) the value. The framework's implicit post-apply
// refresh and empty-plan checks detect any value the server kept.

func TestAccHeartbeatMonitorUnsetSweepBooleansAndTags(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_heartbeat_monitor" "test" {
					name                      = "heartbeat-unset-sweep-basics"
					activated                 = true
					muted                     = true
					use_global_alert_settings = false
					tags                      = ["sweep-a", "sweep-b"]
					heartbeat = {
						period      = 5
						period_unit = "days"
						grace       = 10
						grace_unit  = "minutes"
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"muted",
					"true",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"use_global_alert_settings",
					"false",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"tags.#",
					"2",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"heartbeat.grace",
					"10",
				),
			),
		},
		// The optional attributes are removed, and grace (a required
		// attribute) is reset to 0 to verify that an explicit zero value is
		// actually persisted.
		{
			Config: `
				resource "checkly_heartbeat_monitor" "test" {
					name      = "heartbeat-unset-sweep-basics"
					activated = true
					heartbeat = {
						period      = 5
						period_unit = "days"
						grace       = 0
						grace_unit  = "seconds"
					}
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"muted",
					"false",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"use_global_alert_settings",
					"true",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"heartbeat.grace",
					"0",
				),
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"heartbeat.grace_unit",
					"seconds",
				),
			),
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("checkly_heartbeat_monitor.test", tfjsonpath.New("tags"), emptySet),
			},
		},
	})
}

func TestAccHeartbeatMonitorUnsetSweepTriggerIncident(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		{
			Config: `
				resource "checkly_status_page_service" "test" {
					name = "heartbeat-unset-sweep-service"
				}

				resource "checkly_heartbeat_monitor" "test" {
					name      = "heartbeat-unset-sweep-trigger-incident"
					activated = true
					heartbeat = {
						period      = 5
						period_unit = "days"
						grace       = 0
						grace_unit  = "seconds"
					}
					trigger_incident = {
						service_id         = checkly_status_page_service.test.id
						severity           = "MINOR"
						name               = "Heartbeat sweep incident"
						description        = "Incident trigger for the unset sweep"
						notify_subscribers = false
					}
				}
			`,
			Check: resource.TestCheckResourceAttr(
				"checkly_heartbeat_monitor.test",
				"trigger_incident.%",
				"5",
			),
		},
		{
			Config: `
				resource "checkly_status_page_service" "test" {
					name = "heartbeat-unset-sweep-service"
				}

				resource "checkly_heartbeat_monitor" "test" {
					name      = "heartbeat-unset-sweep-trigger-incident"
					activated = true
					heartbeat = {
						period      = 5
						period_unit = "days"
						grace       = 0
						grace_unit  = "seconds"
					}
				}
			`,
			Check: resource.TestCheckNoResourceAttr(
				"checkly_heartbeat_monitor.test",
				"trigger_incident",
			),
		},
	})
}

func TestAccHeartbeatMonitorAlertChannelSubscriptions(t *testing.T) {
	accTestCase(t, []resource.TestStep{
		// Step 1: Add two alert channel subscriptions.
		{
			Config: `
				resource "checkly_alert_channel" "email_1" {
					email = {
						address = "heartbeat-acs-1@example.com"
					}
				}

				resource "checkly_alert_channel" "email_2" {
					email = {
						address = "heartbeat-acs-2@example.com"
					}
				}

				resource "checkly_alert_channel" "email_3" {
					email = {
						address = "heartbeat-acs-3@example.com"
					}
				}

				resource "checkly_heartbeat_monitor" "test" {
					name      = "heartbeat-alert-channel-sub-test"
					activated = true

					heartbeat = {
						period      = 5
						period_unit = "days"
						grace       = 0
						grace_unit  = "seconds"
					}

					alert_channel_subscriptions = [
						{
							channel_id = checkly_alert_channel.email_1.id
							activated  = true
						},
						{
							channel_id = checkly_alert_channel.email_2.id
							activated  = false
						},
					]
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"alert_channel_subscriptions.#",
					"2",
				),
				testCheckAlertChannelSubscription(
					"checkly_heartbeat_monitor.test",
					"alert_channel_subscriptions",
					"checkly_alert_channel.email_1",
					"true",
				),
				testCheckAlertChannelSubscription(
					"checkly_heartbeat_monitor.test",
					"alert_channel_subscriptions",
					"checkly_alert_channel.email_2",
					"false",
				),
			),
		},
		// Step 2: Change activations and add a third subscription.
		{
			Config: `
				resource "checkly_alert_channel" "email_1" {
					email = {
						address = "heartbeat-acs-1@example.com"
					}
				}

				resource "checkly_alert_channel" "email_2" {
					email = {
						address = "heartbeat-acs-2@example.com"
					}
				}

				resource "checkly_alert_channel" "email_3" {
					email = {
						address = "heartbeat-acs-3@example.com"
					}
				}

				resource "checkly_heartbeat_monitor" "test" {
					name      = "heartbeat-alert-channel-sub-test"
					activated = true

					heartbeat = {
						period      = 5
						period_unit = "days"
						grace       = 0
						grace_unit  = "seconds"
					}

					alert_channel_subscriptions = [
						{
							channel_id = checkly_alert_channel.email_1.id
							activated  = false
						},
						{
							channel_id = checkly_alert_channel.email_2.id
							activated  = true
						},
						{
							channel_id = checkly_alert_channel.email_3.id
							activated  = true
						},
					]
				}
			`,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(
					"checkly_heartbeat_monitor.test",
					"alert_channel_subscriptions.#",
					"3",
				),
				testCheckAlertChannelSubscription(
					"checkly_heartbeat_monitor.test",
					"alert_channel_subscriptions",
					"checkly_alert_channel.email_1",
					"false",
				),
				testCheckAlertChannelSubscription(
					"checkly_heartbeat_monitor.test",
					"alert_channel_subscriptions",
					"checkly_alert_channel.email_2",
					"true",
				),
				testCheckAlertChannelSubscription(
					"checkly_heartbeat_monitor.test",
					"alert_channel_subscriptions",
					"checkly_alert_channel.email_3",
					"true",
				),
			),
		},
		// Step 3: Remove all alert channel subscriptions.
		{
			Config: `
				resource "checkly_alert_channel" "email_1" {
					email = {
						address = "heartbeat-acs-1@example.com"
					}
				}

				resource "checkly_alert_channel" "email_2" {
					email = {
						address = "heartbeat-acs-2@example.com"
					}
				}

				resource "checkly_alert_channel" "email_3" {
					email = {
						address = "heartbeat-acs-3@example.com"
					}
				}

				resource "checkly_heartbeat_monitor" "test" {
					name      = "heartbeat-alert-channel-sub-test"
					activated = true

					heartbeat = {
						period      = 5
						period_unit = "days"
						grace       = 0
						grace_unit  = "seconds"
					}
				}
			`,
			ConfigStateChecks: []statecheck.StateCheck{
				statecheck.ExpectKnownValue("checkly_heartbeat_monitor.test", tfjsonpath.New("alert_channel_subscriptions"), emptySet),
			},
		},
	})
}

func TestHeartbeatMonitorDurationValidator(t *testing.T) {
	heartbeat := func(period types.Int64, periodUnit types.String, grace types.Int64, graceUnit types.String) types.Object {
		return types.ObjectValueMust(heartbeatMonitorHeartbeatAttrTypes, map[string]attr.Value{
			"period":      period,
			"period_unit": periodUnit,
			"expression":  types.StringNull(),
			"timezone":    types.StringNull(),
			"grace":       grace,
			"grace_unit":  graceUnit,
			"ping_token":  types.StringNull(),
		})
	}

	cron := func(expression types.String, grace types.Int64) types.Object {
		return types.ObjectValueMust(heartbeatMonitorHeartbeatAttrTypes, map[string]attr.Value{
			"period":      types.Int64Null(),
			"period_unit": types.StringNull(),
			"expression":  expression,
			"timezone":    types.StringNull(),
			"grace":       grace,
			"grace_unit":  types.StringValue("minutes"),
			"ping_token":  types.StringNull(),
		})
	}

	tests := map[string]struct {
		value     types.Object
		wantError string
	}{
		"null object":                  {value: types.ObjectNull(heartbeatMonitorHeartbeatAttrTypes)},
		"no schedule":                  {value: heartbeat(types.Int64Null(), types.StringNull(), types.Int64Value(1), types.StringValue("hours")), wantError: "A heartbeat needs either period and period_unit, or a cron expression."},
		"unknown period":               {value: heartbeat(types.Int64Unknown(), types.StringValue("seconds"), types.Int64Value(1), types.StringValue("hours"))},
		"valid":                        {value: heartbeat(types.Int64Value(1), types.StringValue("days"), types.Int64Value(1), types.StringValue("hours"))},
		"period too short":             {value: heartbeat(types.Int64Value(29), types.StringValue("seconds"), types.Int64Value(1), types.StringValue("hours")), wantError: "period must be between 30 seconds and 365 days"},
		"period too long":              {value: heartbeat(types.Int64Value(366), types.StringValue("days"), types.Int64Value(1), types.StringValue("hours")), wantError: "period must be between 30 seconds and 365 days"},
		"grace too long":               {value: heartbeat(types.Int64Value(1), types.StringValue("days"), types.Int64Value(366), types.StringValue("days")), wantError: "grace must be less than 365 days"},
		"cron":                         {value: cron(types.StringValue("0 15 * * 1-5"), types.Int64Value(30))},
		"cron, no grace":               {value: cron(types.StringValue("0 15 * * 1-5"), types.Int64Value(0)), wantError: "A heartbeat with a cron expression needs a grace greater than 0."},
		"unknown expression, no grace": {value: cron(types.StringUnknown(), types.Int64Value(0))},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			req := validator.ObjectRequest{
				Path:        path.Root("heartbeat"),
				ConfigValue: tt.value,
			}
			resp := &validator.ObjectResponse{}

			heartbeatMonitorDurationValidator{}.ValidateObject(context.Background(), req, resp)

			if tt.wantError == "" {
				if resp.Diagnostics.HasError() {
					t.Fatalf("unexpected error: %v", resp.Diagnostics)
				}
				return
			}
			if resp.Diagnostics.ErrorsCount() != 1 || resp.Diagnostics.Errors()[0].Detail() != tt.wantError {
				t.Fatalf("expected error %q, got %v", tt.wantError, resp.Diagnostics)
			}
		})
	}
}

func TestHeartbeatMonitorExpressionError(t *testing.T) {
	tests := map[string]string{
		"0 15 * * 1-5":     "",
		"  */15  * * * * ": "",
		"0 9 1 * *":        "",
		"0 15 * *":         "A cron expression has five fields: minute, hour, day of month, month and day of week.",
		"0 0 15 * * 1-5":   "A cron expression has five fields: minute, hour, day of month, month and day of week.",
		"@daily":           "A cron expression has five fields: minute, hour, day of month, month and day of week.",
		"0 9 1 * 1":        "A cron expression restricts the day of month or the day of week, not both: one of them must be *.",
	}
	for expression, want := range tests {
		if got := heartbeatMonitorExpressionError(expression); got != want {
			t.Errorf("heartbeatMonitorExpressionError(%q) = %q, want %q", expression, got, want)
		}
	}
}

func TestHeartbeatMonitorHeartbeatToObject(t *testing.T) {
	ctx := context.Background()
	prior := func(expression, timezone types.String) types.Object {
		return types.ObjectValueMust(heartbeatMonitorHeartbeatAttrTypes, map[string]attr.Value{
			"period":      types.Int64Null(),
			"period_unit": types.StringNull(),
			"expression":  expression,
			"timezone":    timezone,
			"grace":       types.Int64Value(30),
			"grace_unit":  types.StringValue("minutes"),
			"ping_token":  types.StringNull(),
		})
	}
	cron := checkly.Heartbeat{Expression: "0 15 * * 1-5", Timezone: "Europe/Berlin", Grace: 30, GraceUnit: "minutes", PingToken: "token"}

	tests := map[string]struct {
		heartbeat                checkly.Heartbeat
		prior                    types.Object
		wantPeriod               types.Int64
		wantPeriodUnit           types.String
		wantExpression, wantZone types.String
	}{
		"imported cron heartbeat": {
			heartbeat: cron, prior: types.ObjectNull(heartbeatMonitorHeartbeatAttrTypes),
			wantPeriod: types.Int64Null(), wantPeriodUnit: types.StringNull(),
			wantExpression: types.StringValue("0 15 * * 1-5"), wantZone: types.StringValue("Europe/Berlin"),
		},
		"configured forms that the API normalizes": {
			heartbeat: cron, prior: prior(types.StringValue(" 0  15 * * 1-5"), types.StringValue("europe/berlin")),
			wantPeriod: types.Int64Null(), wantPeriodUnit: types.StringNull(),
			wantExpression: types.StringValue(" 0  15 * * 1-5"), wantZone: types.StringValue("europe/berlin"),
		},
		"default time zone": {
			heartbeat:  checkly.Heartbeat{Expression: "0 15 * * 1-5", Timezone: "UTC", Grace: 30, GraceUnit: "minutes"},
			prior:      prior(types.StringValue("0 15 * * 1-5"), types.StringNull()),
			wantPeriod: types.Int64Null(), wantPeriodUnit: types.StringNull(),
			wantExpression: types.StringValue("0 15 * * 1-5"), wantZone: types.StringNull(),
		},
		"period heartbeat": {
			heartbeat:  checkly.Heartbeat{Period: 1, PeriodUnit: "days", Grace: 1, GraceUnit: "hours"},
			prior:      prior(types.StringValue("0 15 * * 1-5"), types.StringValue("Europe/Berlin")),
			wantPeriod: types.Int64Value(1), wantPeriodUnit: types.StringValue("days"),
			wantExpression: types.StringNull(), wantZone: types.StringNull(),
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var diags diag.Diagnostics
			obj := heartbeatMonitorHeartbeatToObject(ctx, tt.heartbeat, tt.prior, &diags)
			got := objectAs[HeartbeatMonitorHeartbeatModel](ctx, obj, &diags)
			if diags.HasError() {
				t.Fatal(diags)
			}
			if !got.Period.Equal(tt.wantPeriod) || !got.PeriodUnit.Equal(tt.wantPeriodUnit) ||
				!got.Expression.Equal(tt.wantExpression) || !got.Timezone.Equal(tt.wantZone) {
				t.Errorf("got period %s %s, expression %s, timezone %s; want %s %s, %s, %s",
					got.Period, got.PeriodUnit, got.Expression, got.Timezone,
					tt.wantPeriod, tt.wantPeriodUnit, tt.wantExpression, tt.wantZone)
			}
		})
	}
}
