package provider

import (
	"context"
	"fmt"
	"testing"

	"github.com/checkly/checkly-go-sdk/v2"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// planLimitError is the error of a create that a rule of the account's plan
// refused.
func planLimitError(limits ...checkly.PlanLimit) *checkly.APIError {
	return &checkly.APIError{
		Method:     "POST",
		Path:       "/v1/checks/url",
		StatusCode: 402,
		Message:    "Not on your plan.",
		PlanLimits: limits,
	}
}

// planValues are the attributes that a test sets in a plan.
type planValues []struct {
	attribute path.Path
	value     any
}

func urlMonitorPlan(t *testing.T, values planValues) tfsdk.Plan {
	t.Helper()
	ctx := context.Background()

	var schemaResp resource.SchemaResponse
	(&URLMonitorResource{}).Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	s := schemaResp.Schema

	plan := tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	for _, v := range values {
		if diags := plan.SetAttribute(ctx, v.attribute, v.value); diags.HasError() {
			t.Fatal(diags)
		}
	}

	return plan
}

func TestAddCheckWriteError(t *testing.T) {
	ctx := context.Background()

	const summary = "Unable to Create URL Monitor"

	allowed := []string{"eu-central-1", "us-east-1", "us-west-1", "ap-southeast-1"}
	deniedLocation := checkly.PlanLimit{Rule: checkly.PlanRuleRunLocation, DeniedLocations: []string{"eu-west-1"}, AllowedLocations: allowed, MaxLocations: 3}
	tooManyLocations := checkly.PlanLimit{Rule: checkly.PlanRuleRunLocation, AllowedLocations: allowed, MaxLocations: 3}
	retry := checkly.PlanLimit{Rule: checkly.PlanRuleUptimeRetryStrategy}
	parallel := checkly.PlanLimit{Rule: checkly.PlanRuleUptimeSchedulingStrategy}
	frequency := checkly.PlanLimit{Rule: checkly.PlanRuleUptimeCheckFrequency}

	tests := map[string]struct {
		plan planValues
		err  error
		// attribute is empty for an error on the whole resource.
		attribute path.Path
		hint      string
	}{
		"location outside the plan": {
			plan:      planValues{{path.Root("locations"), []string{"eu-west-1", "us-east-1"}}},
			err:       planLimitError(deniedLocation),
			attribute: path.Root("locations"),
			hint:      "Your plan doesn't include eu-west-1. Use up to 3 of these locations: eu-central-1, us-east-1, us-west-1, ap-southeast-1.",
		},
		"too many locations": {
			plan:      planValues{{path.Root("locations"), allowed}},
			err:       planLimitError(tooManyLocations),
			attribute: path.Root("locations"),
			hint:      "Your plan includes up to 3 locations. Use up to 3 of these locations: eu-central-1, us-east-1, us-west-1, ap-southeast-1.",
		},
		"location of the check group": {
			plan:      planValues{{path.Root("locations"), []string{"us-east-1"}}, {path.Root("group_id"), int64(1)}},
			err:       planLimitError(deniedLocation),
			attribute: path.Root("group_id"),
			hint:      "Your plan doesn't include eu-west-1. The check group sets this, so change it there. Use up to 3 of these locations: eu-central-1, us-east-1, us-west-1, ap-southeast-1.",
		},
		"location of a monitor in a check group": {
			plan:      planValues{{path.Root("locations"), []string{"eu-west-1"}}, {path.Root("group_id"), int64(1)}},
			err:       planLimitError(deniedLocation),
			attribute: path.Root("locations"),
			hint:      "Your plan doesn't include eu-west-1. Use up to 3 of these locations: eu-central-1, us-east-1, us-west-1, ap-southeast-1. If the check group sets this too, change it there.",
		},
		"location rule without details": {
			plan: planValues{{path.Root("locations"), []string{"eu-west-1"}}},
			err:  planLimitError(checkly.PlanLimit{Rule: checkly.PlanRuleRunLocation}),
		},
		"frequency in seconds": {
			plan:      planValues{{path.Root("frequency"), int64(0)}, {path.Root("frequency_offset"), int64(10)}},
			err:       planLimitError(frequency),
			attribute: path.Root("frequency_offset"),
			hint:      "Your plan doesn't include 10 second checks. Use a longer `frequency_offset`, or remove it and set `frequency` to `1` or more.",
		},
		"frequency in minutes": {
			plan:      planValues{{path.Root("frequency"), int64(1)}},
			err:       planLimitError(frequency),
			attribute: path.Root("frequency"),
			hint:      "Your plan doesn't include 1 minute checks. Use a longer `frequency`.",
		},
		"frequency of a monitor in a check group, which can't set it": {
			plan:      planValues{{path.Root("frequency"), int64(1)}, {path.Root("group_id"), int64(1)}},
			err:       planLimitError(frequency),
			attribute: path.Root("frequency"),
			hint:      "Your plan doesn't include 1 minute checks. Use a longer `frequency`.",
		},
		"parallel scheduling": {
			plan:      planValues{{path.Root("run_parallel"), true}},
			err:       planLimitError(parallel),
			attribute: path.Root("run_parallel"),
			hint:      "Your plan doesn't include parallel scheduling. Set `run_parallel = false`.",
		},
		"parallel scheduling of the check group": {
			plan:      planValues{{path.Root("run_parallel"), false}, {path.Root("group_id"), int64(1)}},
			err:       planLimitError(parallel),
			attribute: path.Root("group_id"),
			hint:      "Your plan doesn't include parallel scheduling. The check group sets this, so change it there. Set `run_parallel = false`.",
		},
		"retry strategy": {
			plan:      planValues{{path.Root("retry_strategy").AtName("type"), "FIXED"}},
			err:       planLimitError(retry),
			attribute: path.Root("retry_strategy").AtName("type"),
			hint:      "Your plan doesn't include this retry strategy. Set `type` to `SINGLE_RETRY` or `NO_RETRIES`.",
		},
		"retry strategy that the hint suggests": {
			plan: planValues{{path.Root("retry_strategy").AtName("type"), "SINGLE_RETRY"}},
			err:  planLimitError(retry),
		},
		"wrapped error": {
			plan:      planValues{{path.Root("run_parallel"), true}},
			err:       fmt.Errorf("retried: %w", planLimitError(parallel)),
			attribute: path.Root("run_parallel"),
			hint:      "Your plan doesn't include parallel scheduling. Set `run_parallel = false`.",
		},
		"unknown rule": {
			plan: planValues{{path.Root("run_parallel"), true}},
			err:  planLimitError(checkly.PlanLimit{Rule: "some-new-rule"}),
		},
		"quantity limit": {
			plan: planValues{{path.Root("run_parallel"), true}},
			err:  planLimitError(),
		},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			var diags diag.Diagnostics
			addCheckWriteError(ctx, &diags, urlMonitorPlan(t, test.plan), summary, test.err)

			wantDetail := "Checkly API error: " + test.err.Error()
			var want diag.Diagnostic = diag.NewErrorDiagnostic(summary, wantDetail)
			if test.hint != "" {
				want = diag.NewAttributeErrorDiagnostic(test.attribute, summary, test.hint+"\n\n"+wantDetail)
			}
			if len(diags) != 1 || !diags[0].Equal(want) {
				t.Errorf("got %#v, want %#v", diags, want)
			}
		})
	}
}

// refusingClient refuses every URL monitor for its scheduling. Calls to any
// other method panic through the nil embedded Client.
type refusingClient struct {
	checkly.Client
}

func (refusingClient) CreateURLMonitor(context.Context, checkly.URLMonitor) (*checkly.URLMonitor, error) {
	return nil, planLimitError(checkly.PlanLimit{Rule: checkly.PlanRuleUptimeSchedulingStrategy})
}

func (refusingClient) UpdateURLMonitor(context.Context, string, checkly.URLMonitor) (*checkly.URLMonitor, error) {
	return nil, planLimitError(checkly.PlanLimit{Rule: checkly.PlanRuleUptimeSchedulingStrategy})
}

// Both writes of a resource point at the attribute.
func TestURLMonitorWriteNamesPlanLimit(t *testing.T) {
	ctx := context.Background()

	r := &URLMonitorResource{client: refusingClient{}}
	plan := urlMonitorPlan(t, planValues{{path.Root("name"), "m"}, {path.Root("run_parallel"), true}})
	state := tfsdk.State{Schema: plan.Schema, Raw: plan.Raw}

	createResp := resource.CreateResponse{State: state}
	r.Create(ctx, resource.CreateRequest{Plan: plan}, &createResp)
	updateResp := resource.UpdateResponse{State: state}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: state}, &updateResp)

	for name, diags := range map[string]diag.Diagnostics{"create": createResp.Diagnostics, "update": updateResp.Diagnostics} {
		if len(diags) != 1 {
			t.Errorf("%s: got %v, want one error", name, diags)
			continue
		}
		attributeError, ok := diags[0].(diag.DiagnosticWithPath)
		if !ok || !attributeError.Path().Equal(path.Root("run_parallel")) {
			t.Errorf("%s: got %#v, want an error on run_parallel", name, diags[0])
		}
	}
}
