package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/checkly/checkly-go-sdk/v2"
)

const (
	// The schema defaults of degraded_response_time and max_response_time,
	// in milliseconds.
	defaultDegradedResponseTime = 10000
	defaultMaxResponseTime      = 20000

	maxGRPCMessages       = 100
	maxGRPCMessagesLength = 64 * 1024
)

// GRPCMonitorStreamTerminationModel describes the request.stream_termination
// attribute data model.
type GRPCMonitorStreamTerminationModel struct {
	DurationSeconds types.Float64 `tfsdk:"duration_seconds"`
	MaxMessages     types.Int64   `tfsdk:"max_messages"`
}

var grpcMonitorStreamTerminationAttrTypes = map[string]attr.Type{
	"duration_seconds": types.Float64Type,
	"max_messages":     types.Int64Type,
}

var (
	_ basetypes.StringTypable                    = grpcMessagesType{}
	_ basetypes.StringValuableWithSemanticEquals = grpcMessagesValue{}
)

type grpcMessagesType struct {
	basetypes.StringType
}

func (t grpcMessagesType) Equal(o attr.Type) bool {
	other, ok := o.(grpcMessagesType)
	return ok && t.StringType.Equal(other.StringType)
}

func (t grpcMessagesType) String() string {
	return "grpcMessagesType"
}

func (t grpcMessagesType) ValueFromString(ctx context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return grpcMessagesValue{StringValue: in}, nil
}

func (t grpcMessagesType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	value, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	stringValue, ok := value.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T", value)
	}
	return grpcMessagesValue{StringValue: stringValue}, nil
}

func (t grpcMessagesType) ValueType(ctx context.Context) attr.Value {
	return grpcMessagesValue{}
}

type grpcMessagesValue struct {
	basetypes.StringValue
}

func (v grpcMessagesValue) Equal(o attr.Value) bool {
	other, ok := o.(grpcMessagesValue)
	return ok && v.StringValue.Equal(other.StringValue)
}

func (v grpcMessagesValue) Type(ctx context.Context) attr.Type {
	return grpcMessagesType{}
}

// PostgreSQL JSONB and API serialization can reorder object keys. Ignore those
// changes while preserving message order, value types, and numeric precision.
func (v grpcMessagesValue) StringSemanticEquals(ctx context.Context, newValuable basetypes.StringValuable) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	newValue, ok := newValuable.(grpcMessagesValue)
	if !ok {
		diags.AddError("Semantic Equality Check Error", fmt.Sprintf("Expected value type %T, got %T.", v, newValuable))
		return false, diags
	}
	return grpcMessagesEqual(v.ValueString(), newValue.ValueString()), diags
}

func grpcMessagesEqual(previous, next string) bool {
	oldValue, err := decodeGRPCMessages(previous)
	if err != nil {
		return false
	}
	newValue, err := decodeGRPCMessages(next)
	if err != nil {
		return false
	}
	toRat := func(n json.Number) any {
		if number, ok := new(big.Rat).SetString(string(n)); ok {
			return number
		}
		return n
	}
	return reflect.DeepEqual(mapGRPCNumbers(oldValue, toRat), mapGRPCNumbers(newValue, toRat))
}

// decodeGRPCMessages decodes JSON text, keeping each number as written.
func decodeGRPCMessages(text string) (any, error) {
	if !json.Valid([]byte(text)) {
		return nil, errors.New("invalid JSON")
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return value, err
}

// mapGRPCNumbers replaces every number in a decoded JSON value with the
// result of f.
func mapGRPCNumbers(value any, f func(json.Number) any) any {
	switch v := value.(type) {
	case json.Number:
		return f(v)
	case []any:
		for i := range v {
			v[i] = mapGRPCNumbers(v[i], f)
		}
	case map[string]any:
		for key, item := range v {
			v[key] = mapGRPCNumbers(item, f)
		}
	}
	return value
}

// inexactGRPCNumber returns the first number in a decoded JSON value that a
// 64-bit floating point value cannot hold, such as an integer above 2^53.
// Checkly stores the messages as JavaScript numbers, so it would store such
// a number rounded.
func inexactGRPCNumber(value any) string {
	inexact := ""
	mapGRPCNumbers(value, func(n json.Number) any {
		if inexact != "" {
			return n
		}
		exact, ok := new(big.Rat).SetString(string(n))
		f, err := strconv.ParseFloat(string(n), 64)
		if !ok || err != nil {
			inexact = string(n)
			return n
		}
		stored, _ := new(big.Rat).SetString(strconv.FormatFloat(f, 'g', -1, 64))
		if stored.Cmp(exact) != 0 {
			inexact = string(n)
		}
		return n
	})
	return inexact
}

// grpcMessagesFromValue converts request.messages to its API representation.
// ValidateConfig checks a value known at plan time; one that becomes known
// only at apply is checked here, as the API would store a rounded number and
// sending an empty sequence as null would remove the stored messages.
func grpcMessagesFromValue(v grpcMessagesValue, diags *diag.Diagnostics) []json.RawMessage {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	var messages []json.RawMessage
	err := validateGRPCMessages(v.ValueString())
	if err == nil {
		err = json.Unmarshal([]byte(v.ValueString()), &messages)
	}
	if err != nil {
		diags.AddAttributeError(path.Root("request").AtName("messages"), "Invalid gRPC Streaming Configuration", err.Error())
		return nil
	}
	return messages
}

// grpcMessagesToValue converts the API representation of the request
// messages to request.messages as jsonencode writes it: object keys sorted
// and numbers in decimal notation without an exponent, so that an imported
// sequence matches its configuration.
func grpcMessagesToValue(messages []json.RawMessage) grpcMessagesValue {
	if messages == nil {
		return grpcMessagesValue{StringValue: types.StringNull()}
	}
	body, _ := json.Marshal(messages)
	if value, err := decodeGRPCMessages(string(body)); err == nil {
		value = mapGRPCNumbers(value, func(n json.Number) any {
			// cty, which jsonencode uses, parses numbers like this and
			// writes them with Text('f', -1).
			f, _, err := big.ParseFloat(string(n), 10, 512, big.ToNearestEven)
			if err != nil {
				return n
			}
			return json.Number(f.Text('f', -1))
		})
		body, _ = json.Marshal(value)
	}
	return grpcMessagesValue{StringValue: types.StringValue(string(body))}
}

func grpcStreamTerminationFromObject(ctx context.Context, obj types.Object, diags *diag.Diagnostics) *checkly.GRPCStreamTermination {
	model := objectAs[GRPCMonitorStreamTerminationModel](ctx, obj, diags)
	if model == nil {
		return nil
	}
	return &checkly.GRPCStreamTermination{
		DurationSeconds: model.DurationSeconds.ValueFloat64(),
		MaxMessages:     int(model.MaxMessages.ValueInt64()),
	}
}

// grpcStreamTerminationToObject converts the API representation of the
// observation limits to the request.stream_termination value. The API
// requires positive limits, so a zero limit is one that is not set.
func grpcStreamTerminationToObject(ctx context.Context, limits *checkly.GRPCStreamTermination, diags *diag.Diagnostics) types.Object {
	if limits == nil {
		return types.ObjectNull(grpcMonitorStreamTerminationAttrTypes)
	}
	model := GRPCMonitorStreamTerminationModel{
		DurationSeconds: types.Float64Null(),
		MaxMessages:     types.Int64Null(),
	}
	if limits.DurationSeconds != 0 {
		model.DurationSeconds = types.Float64Value(limits.DurationSeconds)
	}
	if limits.MaxMessages != 0 {
		model.MaxMessages = types.Int64Value(int64(limits.MaxMessages))
	}
	obj, d := types.ObjectValueFrom(ctx, grpcMonitorStreamTerminationAttrTypes, model)
	diags.Append(d...)
	return obj
}

// grpcStreamingConfig holds the configured values validateGRPCStreaming
// needs. mode is "" and timeout is 0 when not known yet.
type grpcStreamingConfig struct {
	mode        string
	timeout     int64
	message     valueState
	messages    types.String
	termination *GRPCMonitorStreamTerminationModel
}

func validateGRPCStreaming(c grpcStreamingConfig) error {
	messages := !c.messages.IsNull() && !c.messages.IsUnknown()
	if c.mode == "HEALTH" && (messages || c.termination != nil) {
		return errors.New("messages and stream_termination cannot be used when grpc_mode is HEALTH")
	}
	if messages {
		if err := validateGRPCMessages(c.messages.ValueString()); err != nil {
			return err
		}
		if c.message == valueSet {
			return errors.New("use either message or messages, not both")
		}
	}
	if c.termination == nil {
		return nil
	}
	duration, count := c.termination.DurationSeconds, c.termination.MaxMessages
	if duration.IsNull() && count.IsNull() {
		return errors.New("stream_termination requires duration_seconds or max_messages")
	}
	if duration.IsNull() || duration.IsUnknown() {
		return nil
	}
	if duration.ValueFloat64() <= 0 || (c.timeout != 0 && duration.ValueFloat64() >= float64(c.timeout)) {
		return errors.New("duration_seconds must be greater than 0 and below timeout")
	}
	return nil
}

// validateGRPCMessages checks request.messages against the API's limits, and
// rejects a number that Checkly would store rounded.
func validateGRPCMessages(text string) error {
	value, err := decodeGRPCMessages(text)
	items, ok := value.([]any)
	if err != nil || !ok || len(items) == 0 || len(items) > maxGRPCMessages || grpcMessagesSize(value) > maxGRPCMessagesLength {
		return fmt.Errorf("messages must be a JSON array with 1 to %d messages and at most 64 KiB", maxGRPCMessages)
	}
	if number := inexactGRPCNumber(value); number != "" {
		return fmt.Errorf("messages holds the number %s, which Checkly cannot store exactly, as it keeps numbers as 64-bit floating point values. Write it as a string, which JSON for protobuf accepts for 64-bit integer fields", number)
	}
	return nil
}

// grpcMessagesSize returns the size of a decoded request.messages value as
// the API measures it: the UTF-8 bytes of JavaScript's JSON.stringify, which
// writes <, >, &, U+2028 and U+2029 unescaped and numbers in JavaScript's
// format.
func grpcMessagesSize(value any) int {
	switch v := value.(type) {
	case string:
		encoded, _ := json.Marshal(v)
		size := len(encoded)
		for _, r := range v {
			switch r {
			case '<', '>', '&':
				size -= 5 // `\u003c` and the like, against one byte
			case '\u2028', '\u2029':
				size -= 3 // six bytes, against three
			}
		}
		return size
	case json.Number:
		return len(javaScriptNumber(v))
	case []any:
		size := 2 + max(len(v)-1, 0)
		for _, item := range v {
			size += grpcMessagesSize(item)
		}
		return size
	case map[string]any:
		size := 2 + max(len(v)-1, 0)
		for key, item := range v {
			size += grpcMessagesSize(key) + 1 + grpcMessagesSize(item)
		}
		return size
	case bool:
		if v {
			return 4
		}
		return 5
	}
	return 4 // null
}

// javaScriptNumber formats a number as JavaScript does: in decimal notation
// from 1e-6 up to 1e21, and in exponent notation such as 1e+21 or 1e-7
// outside that range.
func javaScriptNumber(n json.Number) string {
	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil {
		return string(n)
	}
	if f == 0 {
		return "0" // also for -0
	}
	if abs := math.Abs(f); abs >= 1e-6 && abs < 1e21 {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	text := strconv.FormatFloat(f, 'e', -1, 64)
	mantissa, exponent, _ := strings.Cut(text, "e")
	sign, digits := exponent[:1], strings.TrimLeft(exponent[1:], "0")
	return mantissa + "e" + sign + digits
}

// grpcStreamDurationWarning explains why a configured duration_seconds makes
// every run that reads the stream for the full duration fail or degrade: the
// time spent reading counts as response time. Unset response time limits are
// the schema defaults; it returns "" when no limit is reached or a value is
// not known yet.
func grpcStreamDurationWarning(duration types.Float64, degraded, maxResponse types.Int64) string {
	if duration.IsNull() || duration.IsUnknown() || degraded.IsUnknown() || maxResponse.IsUnknown() {
		return ""
	}
	limit := func(v types.Int64, def int64) int64 {
		if v.IsNull() {
			return def
		}
		return v.ValueInt64()
	}
	milliseconds := duration.ValueFloat64() * 1000
	switch {
	case milliseconds >= float64(limit(maxResponse, defaultMaxResponseTime)):
		return fmt.Sprintf("The time spent reading a stream counts as response time, so a run that reads for the full %g seconds of duration_seconds fails at max_response_time (%d ms). Keep duration_seconds below max_response_time.", duration.ValueFloat64(), limit(maxResponse, defaultMaxResponseTime))
	case milliseconds >= float64(limit(degraded, defaultDegradedResponseTime)):
		return fmt.Sprintf("The time spent reading a stream counts as response time, so a run that reads for the full %g seconds of duration_seconds is degraded at degraded_response_time (%d ms). Keep duration_seconds below degraded_response_time.", duration.ValueFloat64(), limit(degraded, defaultDegradedResponseTime))
	}
	return ""
}
