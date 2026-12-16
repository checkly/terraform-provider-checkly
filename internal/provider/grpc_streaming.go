package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/checkly/checkly-go-sdk/v2"
)

const (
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
	decode := func(text string) (any, error) {
		if !json.Valid([]byte(text)) {
			return nil, errors.New("invalid JSON")
		}
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.UseNumber()
		var value any
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		return normalizeGRPCNumbers(value), nil
	}
	oldValue, err := decode(previous)
	if err != nil {
		return false
	}
	newValue, err := decode(next)
	return err == nil && reflect.DeepEqual(oldValue, newValue)
}

func normalizeGRPCNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		if number, ok := new(big.Rat).SetString(string(v)); ok {
			return number
		}
	case []any:
		for i := range v {
			v[i] = normalizeGRPCNumbers(v[i])
		}
	case map[string]any:
		for key, item := range v {
			v[key] = normalizeGRPCNumbers(item)
		}
	}
	return value
}

// grpcMessagesFromValue converts request.messages to its API representation.
// ValidateConfig has checked that a known value is a JSON array.
func grpcMessagesFromValue(v grpcMessagesValue) []json.RawMessage {
	if v.IsNull() || v.IsUnknown() || v.ValueString() == "" {
		return nil
	}
	var messages []json.RawMessage
	_ = json.Unmarshal([]byte(v.ValueString()), &messages)
	return messages
}

// grpcMessagesToValue converts the API representation of the request
// messages to request.messages, with object keys sorted as jsonencode sorts
// them, so that an imported sequence matches its configuration.
func grpcMessagesToValue(messages []json.RawMessage) grpcMessagesValue {
	if messages == nil {
		return grpcMessagesValue{StringValue: types.StringNull()}
	}
	body, _ := json.Marshal(messages)
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if decoder.Decode(&value) == nil {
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
		text := c.messages.ValueString()
		var sequence []json.RawMessage
		var compact bytes.Buffer
		if json.Unmarshal([]byte(text), &sequence) != nil || len(sequence) == 0 || len(sequence) > maxGRPCMessages || json.Compact(&compact, []byte(text)) != nil || compact.Len() > maxGRPCMessagesLength {
			return fmt.Errorf("messages must be a JSON array with 1 to %d messages and at most 64 KiB", maxGRPCMessages)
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
