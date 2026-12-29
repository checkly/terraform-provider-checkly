package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/checkly/checkly-go-sdk/v2"
)

// planLimitHint says which attribute the account's plan does not allow and
// what to change.
type planLimitHint struct {
	attribute path.Path
	problem   string
	fix       string
	// fromResource is false when the resource's own value is fine, so that
	// only its check group can have set the refused one.
	fromResource bool
	// groupCanSet is whether a check group can replace the resource's value.
	groupCanSet bool
}

// addCheckWriteError adds the diagnostic for a failed create or update of a
// check or monitor. When the API names the rule of the account's plan that
// refused it, the error is on the attribute to change, with a hint above the
// API error. Other errors get the generic API error under summary.
func addCheckWriteError(ctx context.Context, diags *diag.Diagnostics, plan tfsdk.Plan, summary string, err error) {
	var apiErr *checkly.APIError
	if errors.As(err, &apiErr) {
		for _, limit := range apiErr.PlanLimits {
			hint, ok := planLimitHintFor(ctx, plan, limit)
			if !ok {
				continue
			}

			attribute, text := hint.attribute, hint.problem+" "+hint.fix
			if hint.groupCanSet && hasCheckGroup(ctx, plan) {
				if hint.fromResource {
					text += " If the check group sets this too, change it there."
				} else {
					attribute = path.Root(groupIDAttributeName)
					text = hint.problem + " The check group sets this, so change it there. " + hint.fix
				}
			} else if !hint.fromResource {
				continue
			}

			diags.AddAttributeError(attribute, summary, fmt.Sprintf("%s\n\nCheckly API error: %s", text, err))
			return
		}
	}

	addAPIError(diags, summary, err)
}

// planLimitHintFor returns the hint for limit, or false for a rule without
// one and for a resource without the attribute the rule is about.
func planLimitHintFor(ctx context.Context, plan tfsdk.Plan, limit checkly.PlanLimit) (planLimitHint, bool) {
	switch limit.Rule {
	case checkly.PlanRuleUptimeCheckFrequency, checkly.PlanRuleAPICheckFrequency, checkly.PlanRuleBrowserCheckFrequency:
		var frequency, offset types.Int64
		attribute := path.Root(frequencyAttributeName)
		if !planAttribute(ctx, plan, attribute, &frequency) || frequency.IsNull() {
			return planLimitHint{}, false
		}
		interval, fix := fmt.Sprintf("%d minute", frequency.ValueInt64()), "Use a longer `frequency`."
		if frequency.ValueInt64() == 0 {
			attribute = path.Root(frequencyOffsetAttributeName)
			if !planAttribute(ctx, plan, attribute, &offset) || offset.IsNull() {
				return planLimitHint{}, false
			}
			// frequency_offset is only valid with a frequency of 0.
			interval = fmt.Sprintf("%d second", offset.ValueInt64())
			fix = "Use a longer `frequency_offset`, or remove it and set `frequency` to `1` or more."
		}
		return planLimitHint{
			attribute:    attribute,
			problem:      fmt.Sprintf("Your plan doesn't include %s checks.", interval),
			fix:          fix,
			fromResource: true,
		}, true

	case checkly.PlanRuleUptimeRetryStrategy:
		var strategy types.String
		attribute := path.Root(retryStrategyAttributeName).AtName("type")
		if !planAttribute(ctx, plan, attribute, &strategy) {
			return planLimitHint{}, false
		}
		return planLimitHint{
			attribute:    attribute,
			problem:      "Your plan doesn't include this retry strategy.",
			fix:          "Set `type` to `SINGLE_RETRY` or `NO_RETRIES`.",
			fromResource: slices.Contains([]string{"FIXED", "LINEAR", "EXPONENTIAL"}, strategy.ValueString()),
			groupCanSet:  true,
		}, true

	case checkly.PlanRuleUptimeSchedulingStrategy:
		var runParallel types.Bool
		attribute := path.Root(runParallelAttributeName)
		if !planAttribute(ctx, plan, attribute, &runParallel) {
			return planLimitHint{}, false
		}
		return planLimitHint{
			attribute:    attribute,
			problem:      "Your plan doesn't include parallel scheduling.",
			fix:          "Set `run_parallel = false`.",
			fromResource: runParallel.ValueBool(),
			groupCanSet:  true,
		}, true

	case checkly.PlanRuleRunLocation:
		var locations types.Set
		attribute := path.Root(locationsAttributeName)
		if len(limit.AllowedLocations) == 0 || limit.MaxLocations == 0 || !planAttribute(ctx, plan, attribute, &locations) {
			return planLimitHint{}, false
		}
		var diags diag.Diagnostics
		own := stringsFromSetOrEmpty(ctx, locations, &diags)
		problem := fmt.Sprintf("Your plan includes up to %d locations.", limit.MaxLocations)
		fromResource := len(own) > limit.MaxLocations
		if len(limit.DeniedLocations) > 0 {
			problem = fmt.Sprintf("Your plan doesn't include %s.", strings.Join(limit.DeniedLocations, ", "))
			fromResource = slices.ContainsFunc(own, func(location string) bool {
				return slices.Contains(limit.DeniedLocations, location)
			})
		}
		return planLimitHint{
			attribute:    attribute,
			problem:      problem,
			fix:          fmt.Sprintf("Use up to %d of these locations: %s.", limit.MaxLocations, strings.Join(limit.AllowedLocations, ", ")),
			fromResource: fromResource,
			groupCanSet:  true,
		}, true
	}

	return planLimitHint{}, false
}

// hasCheckGroup reports whether the resource is in a check group, whose
// settings replace the resource's own.
func hasCheckGroup(ctx context.Context, plan tfsdk.Plan) bool {
	var groupID types.Int64
	return planAttribute(ctx, plan, path.Root(groupIDAttributeName), &groupID) && !groupID.IsNull()
}

// planAttribute reads an attribute of plan into target. It returns false for
// an attribute that the resource does not have.
func planAttribute(ctx context.Context, plan tfsdk.Plan, attribute path.Path, target any) bool {
	return !plan.GetAttribute(ctx, attribute, target).HasError()
}
