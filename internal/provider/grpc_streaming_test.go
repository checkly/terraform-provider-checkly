package provider

import (
	"context"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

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

func TestGRPCMessagesSizeMatchesAPI(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text string
		want int
	}{
		{`[ {"a": 1} ]`, len(`[{"a":1}]`)},
		{`["\u003c\u003e\u0026"]`, len(`["<>&"]`)},
		{`["\u00e9"]`, len(`["é"]`)},
		{`["\u2028\u2029"]`, len("[\"\u2028\u2029\"]")},
		// A backslash followed by the text u2028 is no separator.
		{`["\\u2028"]`, len(`["\\u2028"]`)},
		// JSON.stringify writes numbers in JavaScript's format.
		{`[0.0000001, 1000000000000000000000, 1e20, 0.000001, -0, 2.50]`, len(`[1e-7,1e+21,100000000000000000000,0.000001,0,2.5]`)},
		{`[true, false, null, {"k": [], "l": {}}]`, len(`[true,false,null,{"k":[],"l":{}}]`)},
	} {
		value, err := decodeGRPCMessages(tc.text)
		if err != nil {
			t.Fatal(err)
		}
		if got := grpcMessagesSize(value); got != tc.want {
			t.Errorf("grpcMessagesSize(%s) = %d, want %d", tc.text, got, tc.want)
		}
	}
	// jsonencode escapes <, > and &, which the API does not count as six
	// bytes each, so a sequence at the limit must pass.
	text := `["` + strings.Repeat(`\u003c`, 64*1024-4) + `"]`
	if err := validateGRPCStreaming(grpcStreamingConfig{mode: "BEHAVIOR", timeout: 60, messages: types.StringValue(text)}); err != nil {
		t.Errorf("escaped sequence at the limit rejected: %v", err)
	}
}

func TestGRPCStreamDurationWarning(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                  string
		duration              types.Float64
		degraded, maxResponse types.Int64
		want                  string
	}{
		{name: "below defaults", duration: types.Float64Value(9.5), degraded: types.Int64Null(), maxResponse: types.Int64Null()},
		{name: "default degraded", duration: types.Float64Value(10), degraded: types.Int64Null(), maxResponse: types.Int64Null(), want: "degraded_response_time (10000 ms)"},
		{name: "default max", duration: types.Float64Value(20), degraded: types.Int64Null(), maxResponse: types.Int64Null(), want: "max_response_time (20000 ms)"},
		{name: "raised limits", duration: types.Float64Value(30), degraded: types.Int64Value(40000), maxResponse: types.Int64Value(50000)},
		{name: "configured max", duration: types.Float64Value(5), degraded: types.Int64Value(1000), maxResponse: types.Int64Value(5000), want: "max_response_time (5000 ms)"},
		{name: "unknown limit", duration: types.Float64Value(30), degraded: types.Int64Unknown(), maxResponse: types.Int64Null()},
		{name: "count only", duration: types.Float64Null(), degraded: types.Int64Null(), maxResponse: types.Int64Null()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := grpcStreamDurationWarning(tc.duration, tc.degraded, tc.maxResponse)
			if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Fatalf("warning = %q, want it to contain %q", got, tc.want)
			}
		})
	}
}

// TestGRPCStreamingRemovalClearsStoredSettings sends the update of a monitor
// whose messages and stream_termination were removed from the configuration
// through the SDK client, and asserts that both go out as null: the update
// endpoint keeps the stored value of an omitted field.
func TestGRPCStreamingRemovalClearsStoredSettings(t *testing.T) {
	t.Parallel()
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","name":"m","request":{"url":"grpc.example.com","grpcConfig":{"mode":"BEHAVIOR"}}}`))
	}))
	defer server.Close()
	client, err := checkly.NewClient(
		checkly.WithBaseURL(server.URL),
		checkly.WithAuth("test-key", "00000000-0000-4000-8000-000000000000"),
		checkly.WithHTTPClient(server.Client()),
	)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	var diags diag.Diagnostics
	model := GRPCMonitorRequestModel{
		Host:              types.StringValue("grpc.example.com"),
		Port:              types.Int64Value(443),
		GRPCMode:          types.StringValue("BEHAVIOR"),
		Method:            types.StringValue("example.Chat/Exchange"),
		Message:           types.StringValue(""),
		Messages:          grpcMessagesValue{StringValue: types.StringNull()},
		StreamTermination: types.ObjectNull(grpcMonitorStreamTerminationAttrTypes),
		Metadata:          types.SetNull(types.ObjectType{AttrTypes: grpcMonitorMetadataAttrTypes}),
		Assertions:        types.SetNull(types.ObjectType{AttrTypes: assertionAttrTypes}),
	}
	request := grpcMonitorRequestFromModel(ctx, model, &diags)
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if _, err := client.UpdateGRPCMonitor(ctx, "1", checkly.GRPCMonitor{Name: "m", Request: request}); err != nil {
		t.Fatal(err)
	}

	var payload struct {
		Request struct {
			GRPCConfig map[string]json.RawMessage `json:"grpcConfig"`
		} `json:"request"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decoding %s: %v", body, err)
	}
	for _, key := range []string{"messages", "streamTermination"} {
		if got, ok := payload.Request.GRPCConfig[key]; !ok || string(got) != "null" {
			t.Errorf("%s = %s (present %v), want null in %s", key, got, ok, body)
		}
	}
}

func TestGRPCMessagesNumbers(t *testing.T) {
	t.Parallel()
	behavior := func(messages string) grpcStreamingConfig {
		return grpcStreamingConfig{mode: "BEHAVIOR", timeout: 60, messages: types.StringValue(messages)}
	}
	for _, text := range []string{`[{"n":0.1}]`, `[{"n":1e21}]`, `[{"n":9007199254740992}]`, `[{"n":-2.5e-7}]`} {
		if err := validateGRPCStreaming(behavior(text)); err != nil {
			t.Errorf("%s rejected: %v", text, err)
		}
	}
	for _, text := range []string{`[{"id":1234567890123456789}]`, `[{"n":9007199254740993}]`, `[{"n":1e400}]`} {
		if err := validateGRPCStreaming(behavior(text)); err == nil || !strings.Contains(err.Error(), "cannot store exactly") {
			t.Errorf("%s: error = %v, want one about storing the number exactly", text, err)
		}
	}

	// The API answers with JavaScript's number text; state holds what
	// jsonencode writes for the same value, so an import plans no change.
	got := grpcMessagesToValue([]json.RawMessage{json.RawMessage(`{"z":1e+21,"a":1e-7,"m":[2.5,-3]}`)}).ValueString()
	if want := `[{"a":0.0000001,"m":[2.5,-3],"z":1000000000000000000000}]`; got != want {
		t.Errorf("grpcMessagesToValue = %s, want %s", got, want)
	}
}

func TestGRPCMessagesFromValueRejectsValuesKnownAtApply(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"[]", "{}", "{", `[{"id":1234567890123456789}]`} {
		var diags diag.Diagnostics
		if got := grpcMessagesFromValue(grpcMessagesValue{StringValue: types.StringValue(text)}, &diags); got != nil || !diags.HasError() {
			t.Errorf("%s: messages = %s, diagnostics %v, want an error", text, got, diags)
		}
	}
}

// TestGRPCMonitorValidateConfigStreamDurationWarning runs ValidateConfig to
// check that the warning reads the response time limits of the monitor and
// is attached to duration_seconds.
func TestGRPCMonitorValidateConfigStreamDurationWarning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var schemaResp resource.SchemaResponse
	NewGRPCMonitorResource().Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	objectType := schemaResp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	requestType := objectType.AttributeTypes["request"].(tftypes.Object)
	limitsType := requestType.AttributeTypes["stream_termination"].(tftypes.Object)
	number := func(v float64) tftypes.Value { return tftypes.NewValue(tftypes.Number, big.NewFloat(v)) }

	for _, tc := range []struct {
		name                  string
		degraded, maxResponse tftypes.Value
		want                  string
	}{
		{name: "defaults", degraded: tftypes.NewValue(tftypes.Number, nil), maxResponse: tftypes.NewValue(tftypes.Number, nil), want: "degraded_response_time (10000 ms)"},
		{name: "raised limits", degraded: number(20000), maxResponse: number(30000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := objectWith(requestType, map[string]tftypes.Value{
				"host":      tftypes.NewValue(tftypes.String, "grpc.example.com"),
				"port":      number(443),
				"grpc_mode": tftypes.NewValue(tftypes.String, "BEHAVIOR"),
				"method":    tftypes.NewValue(tftypes.String, "example.Chat/Exchange"),
				"stream_termination": objectWith(limitsType, map[string]tftypes.Value{
					"duration_seconds": number(15),
				}),
			})
			config := tfsdk.Config{Schema: schemaResp.Schema, Raw: objectWith(objectType, map[string]tftypes.Value{
				"degraded_response_time": tc.degraded,
				"max_response_time":      tc.maxResponse,
				"request":                request,
			})}
			var resp resource.ValidateConfigResponse
			NewGRPCMonitorResource().(resource.ResourceWithValidateConfig).ValidateConfig(ctx, resource.ValidateConfigRequest{Config: config}, &resp)
			if resp.Diagnostics.HasError() {
				t.Fatal(resp.Diagnostics)
			}
			warnings := resp.Diagnostics.Warnings()
			if tc.want == "" {
				if len(warnings) != 0 {
					t.Fatalf("unexpected warnings: %v", warnings)
				}
				return
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0].Detail(), tc.want) {
				t.Fatalf("warnings = %v, want one containing %q", warnings, tc.want)
			}
			withPath, ok := warnings[0].(diag.DiagnosticWithPath)
			if want := path.Root("request").AtName("stream_termination").AtName("duration_seconds"); !ok || !withPath.Path().Equal(want) {
				t.Fatalf("warning path = %v, want %v", warnings[0], want)
			}
		})
	}
}

// TestGRPCMonitorRequestFromModelRejectsStreamingInHealthMode covers a
// grpc_mode that is known only at apply: ValidateConfig cannot reject it, and
// the API would discard the streaming settings of a HEALTH monitor.
func TestGRPCMonitorRequestFromModelRejectsStreamingInHealthMode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	limits := types.ObjectValueMust(grpcMonitorStreamTerminationAttrTypes, map[string]attr.Value{
		"duration_seconds": types.Float64Null(),
		"max_messages":     types.Int64Value(1),
	})
	for name, model := range map[string]GRPCMonitorRequestModel{
		"messages": {
			Messages:          grpcMessagesValue{StringValue: types.StringValue("[{}]")},
			StreamTermination: types.ObjectNull(grpcMonitorStreamTerminationAttrTypes),
		},
		"stream_termination": {
			Messages:          grpcMessagesValue{StringValue: types.StringNull()},
			StreamTermination: limits,
		},
	} {
		t.Run(name, func(t *testing.T) {
			model.GRPCMode = types.StringValue("HEALTH")
			model.Metadata = types.SetNull(types.ObjectType{AttrTypes: grpcMonitorMetadataAttrTypes})
			model.Assertions = types.SetNull(types.ObjectType{AttrTypes: assertionAttrTypes})
			var diags diag.Diagnostics
			grpcMonitorRequestFromModel(ctx, model, &diags)
			if !diags.HasError() {
				t.Fatal("HEALTH mode with streaming settings converted without an error")
			}
		})
	}
}

// TestGRPCMessagesToValueMatchesTerraformExport pins what the provider reads
// back for a message sequence holding hard cases: unusual keys, escapes, lone
// surrogates and numbers JavaScript writes in exponent form. testdata holds
// the API's JSON (api.json) and the expected value of request.messages
// (read.json). Checkly's Terraform export pins the same pair in its own
// tests (TRICKY_GRPC_MESSAGES and TRICKY_GRPC_MESSAGES_READ), as the string
// that jsonencode makes of the HCL it writes, so that an exported monitor
// plans no change after import. A change to how the provider reads messages
// back must change both copies together.
func TestGRPCMessagesToValueMatchesTerraformExport(t *testing.T) {
	t.Parallel()
	api, err := os.ReadFile("testdata/grpc-messages/api.json")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/grpc-messages/read.json")
	if err != nil {
		t.Fatal(err)
	}
	var messages []json.RawMessage
	if err := json.Unmarshal(api, &messages); err != nil {
		t.Fatal(err)
	}
	if got := grpcMessagesToValue(messages).ValueString(); got != string(want) {
		t.Errorf("grpcMessagesToValue =\n%s\nwant\n%s", got, want)
	}
}
