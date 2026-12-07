package ipsec

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// normalizePEM turns line endings into \n, trims the whitespace around every
// line and drops leading and trailing blank lines, so the same key compares
// equal however it was pasted or stored.
func normalizePEM(s string) string {
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

// pemType is a string type whose values compare equal when their normalised
// PEM is equal, so a key that differs only in whitespace plans no diff.
type pemType struct {
	basetypes.StringType
}

var _ basetypes.StringTypable = pemType{}

func (t pemType) Equal(o attr.Type) bool {
	other, ok := o.(pemType)
	return ok && t.StringType.Equal(other.StringType)
}

func (t pemType) String() string { return "pemType" }

func (t pemType) ValueFromString(ctx context.Context, in basetypes.StringValue) (basetypes.StringValuable, diag.Diagnostics) {
	return pemValue{StringValue: in}, nil
}

func (t pemType) ValueFromTerraform(ctx context.Context, in tftypes.Value) (attr.Value, error) {
	attrValue, err := t.StringType.ValueFromTerraform(ctx, in)
	if err != nil {
		return nil, err
	}
	stringValue, ok := attrValue.(basetypes.StringValue)
	if !ok {
		return nil, fmt.Errorf("unexpected value type %T", attrValue)
	}
	value, diags := t.ValueFromString(ctx, stringValue)
	if diags.HasError() {
		return nil, fmt.Errorf("converting to pemValue: %v", diags)
	}
	return value, nil
}

func (t pemType) ValueType(ctx context.Context) attr.Value { return pemValue{} }

type pemValue struct {
	basetypes.StringValue
}

var _ basetypes.StringValuableWithSemanticEquals = pemValue{}

func (v pemValue) Equal(o attr.Value) bool {
	other, ok := o.(pemValue)
	return ok && v.StringValue.Equal(other.StringValue)
}

func (v pemValue) Type(ctx context.Context) attr.Type { return pemType{} }

func (v pemValue) StringSemanticEquals(ctx context.Context, newValuable basetypes.StringValuable) (bool, diag.Diagnostics) {
	other, ok := newValuable.(pemValue)
	if !ok {
		return false, diag.Diagnostics{diag.NewErrorDiagnostic("Semantic equality check error",
			fmt.Sprintf("Expected a pemValue, got %T. Please report this issue to the provider developers.", newValuable))}
	}
	return normalizePEM(v.ValueString()) == normalizePEM(other.ValueString()), nil
}

// String redacts the key so it never reaches a log or a diagnostic; null and
// unknown keep their usual rendering.
func (v pemValue) String() string {
	if v.IsNull() || v.IsUnknown() {
		return v.StringValue.String()
	}
	return "<redacted PEM>"
}

func newPEMValue(s string) pemValue { return pemValue{StringValue: basetypes.NewStringValue(s)} }
