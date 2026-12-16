package provider

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/checkly/checkly-go-sdk/v2"
)

func TestGRPCStreamingResourceRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var diags diag.Diagnostics
	request := checkly.GRPCRequest{URL: "grpc.example.com", Port: 50051, Timeout: 60, GRPCConfig: checkly.GRPCConfig{Mode: "BEHAVIOR", Messages: []json.RawMessage{json.RawMessage(`{"name":"first"}`)}, StreamTermination: &checkly.GRPCStreamTermination{DurationSeconds: 10.5, MaxMessages: 5}}}
	model := objectAs[GRPCMonitorRequestModel](ctx, grpcMonitorRequestToObject(ctx, request, &diags), &diags)
	if diags.HasError() || model == nil {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	config := grpcMonitorRequestFromModel(ctx, *model, &diags).GRPCConfig
	if len(config.Messages) != 1 || string(config.Messages[0]) != `{"name":"first"}` || config.StreamTermination == nil || config.StreamTermination.DurationSeconds != 10.5 || config.StreamTermination.MaxMessages != 5 {
		t.Fatalf("lost streaming settings: %+v", config)
	}

	request.GRPCConfig.Messages = nil
	request.GRPCConfig.StreamTermination = &checkly.GRPCStreamTermination{MaxMessages: 5}
	model = objectAs[GRPCMonitorRequestModel](ctx, grpcMonitorRequestToObject(ctx, request, &diags), &diags)
	if diags.HasError() || model == nil {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	limits := objectAs[GRPCMonitorStreamTerminationModel](ctx, model.StreamTermination, &diags)
	if !model.Messages.IsNull() || limits == nil || !limits.DurationSeconds.IsNull() || limits.MaxMessages.ValueInt64() != 5 {
		t.Fatalf("unset streaming settings not null: %+v", model)
	}

	request.GRPCConfig.StreamTermination = nil
	model = objectAs[GRPCMonitorRequestModel](ctx, grpcMonitorRequestToObject(ctx, request, &diags), &diags)
	if diags.HasError() || model == nil {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	config = grpcMonitorRequestFromModel(ctx, *model, &diags).GRPCConfig
	if !model.StreamTermination.IsNull() || config.Messages != nil || config.StreamTermination != nil {
		t.Fatalf("removed streaming settings not cleared: %+v", config)
	}
}

func TestGRPCStreamingValidation(t *testing.T) {
	t.Parallel()
	limits := func(duration types.Float64, count types.Int64) *GRPCMonitorStreamTerminationModel {
		return &GRPCMonitorStreamTerminationModel{DurationSeconds: duration, MaxMessages: count}
	}
	behavior := func(messages string) grpcStreamingConfig {
		return grpcStreamingConfig{mode: "BEHAVIOR", timeout: 60, messages: types.StringValue(messages)}
	}
	for _, test := range []struct {
		name      string
		config    grpcStreamingConfig
		wantError string
	}{
		{name: "sequence", config: behavior(`[{}, {"name":"second"}]`)},
		{name: "unknown sequence", config: grpcStreamingConfig{mode: "BEHAVIOR", timeout: 60, messages: types.StringUnknown()}},
		{name: "limits", config: grpcStreamingConfig{mode: "BEHAVIOR", timeout: 60, messages: types.StringNull(), termination: limits(types.Float64Value(10.5), types.Int64Value(5))}},
		{name: "unknown timeout", config: grpcStreamingConfig{mode: "BEHAVIOR", messages: types.StringNull(), termination: limits(types.Float64Value(100), types.Int64Null())}},
		{name: "conflicting inputs", config: grpcStreamingConfig{mode: "BEHAVIOR", timeout: 60, message: valueSet, messages: types.StringValue("[{}]")}, wantError: "not both"},
		{name: "empty sequence", config: behavior("[]"), wantError: "JSON array"},
		{name: "empty string", config: behavior(""), wantError: "JSON array"},
		{name: "invalid JSON", config: behavior("{"), wantError: "JSON array"},
		{name: "object", config: behavior("{}"), wantError: "JSON array"},
		{name: "too many messages", config: behavior("[" + strings.Repeat("{},", 100) + "{}]"), wantError: "JSON array"},
		{name: "too large", config: behavior(`["` + strings.Repeat("a", 64*1024) + `"]`), wantError: "JSON array"},
		{name: "health", config: grpcStreamingConfig{mode: "HEALTH", messages: types.StringValue("[{}]")}, wantError: "HEALTH"},
		{name: "health limits", config: grpcStreamingConfig{mode: "HEALTH", messages: types.StringNull(), termination: limits(types.Float64Null(), types.Int64Value(1))}, wantError: "HEALTH"},
		{name: "empty limits", config: grpcStreamingConfig{mode: "BEHAVIOR", timeout: 60, messages: types.StringNull(), termination: limits(types.Float64Null(), types.Int64Null())}, wantError: "requires duration_seconds or max_messages"},
		{name: "zero duration", config: grpcStreamingConfig{mode: "BEHAVIOR", timeout: 60, messages: types.StringNull(), termination: limits(types.Float64Value(0), types.Int64Null())}, wantError: "duration_seconds"},
		{name: "deadline", config: grpcStreamingConfig{mode: "BEHAVIOR", timeout: 10, messages: types.StringNull(), termination: limits(types.Float64Value(10), types.Int64Null())}, wantError: "below timeout"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validateGRPCStreaming(test.config)
			if test.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("error = %v, want it to contain %q", err, test.wantError)
			}
		})
	}
}

func TestGRPCMessageSequenceDiffPreservesMeaning(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		previous, next string
		equal          bool
	}{
		{`[{"a":1,"b":2}]`, `[ {"b":2,"a":1} ]`, true},
		{`[{"number":1e3}]`, `[{"number":1000}]`, true},
		{`[{"number":1}]`, `[{"number":"1"}]`, false},
		{`[{"number":9007199254740992}]`, `[{"number":9007199254740993}]`, false},
		{`[{"id":1},{"id":2}]`, `[{"id":2},{"id":1}]`, false},
	} {
		previous := grpcMessagesValue{StringValue: types.StringValue(tc.previous)}
		next := grpcMessagesValue{StringValue: types.StringValue(tc.next)}
		got, diags := previous.StringSemanticEquals(context.Background(), next)
		if diags.HasError() || got != tc.equal {
			t.Fatalf("sequence diff equality = %v, want %v for %s and %s", got, tc.equal, tc.previous, tc.next)
		}
	}
}
