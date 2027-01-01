package provider

import (
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyrolab/terraform-provider-cotto/internal/client"
)

func TestCheckValidation(t *testing.T) {
	s := types.StringValue
	n := types.Int64Value
	service := types.StringUnknown()
	for _, m := range []checkModel{
		{Kind: s("alerts")},
		{Kind: s("alerts"), Name: s("example"), Threshold: n(3)},
		{Kind: s("alerts"), Name: s("example"), Mode: s("flip_state")},
		{Kind: s("webhook")},
		{Kind: s("webhook"), ServiceID: service, Name: s("example")},
		{Kind: s("webhook"), ServiceID: service, Interval: n(60)},
		{Kind: s("heartbeat"), ServiceID: service, Interval: n(60)},
		{Kind: s("heartbeat"), ServiceID: service, Interval: n(60), Grace: n(0), Threshold: n(2)},
		{Kind: s("http"), ServiceID: service, Interval: n(60)},
		{Kind: s("http"), ServiceID: service, Interval: n(60), Target: types.ObjectUnknown(targetTypes), Trigger: s("rotate")},
	} {
		if !m.validate().HasError() {
			t.Errorf("accepted invalid %s check", m.Kind)
		}
	}
	for _, m := range []checkModel{
		{Kind: types.StringUnknown()},
		{Kind: s("alerts"), Name: s("example")},
		{Kind: s("heartbeat"), ServiceID: service, Interval: n(30), Grace: n(0)},
		{Kind: s("webhook"), ServiceID: service},
		{Kind: s("http"), ServiceID: service, Interval: n(60), Target: types.ObjectUnknown(targetTypes)},
	} {
		if d := m.validate(); d.HasError() {
			t.Error(d)
		}
	}
}

func TestTargetValidation(t *testing.T) {
	obj := types.ObjectValueMust(
		targetTypes,
		map[string]attr.Value{
			"url":                  types.StringValue("https://app.example.test"),
			"method":               types.StringValue("HEAD"),
			"expected_statuses":    types.ListUnknown(types.Int64Type),
			"keyword":              types.StringValue("example"),
			"latency_threshold_ms": types.Int64Null(),
		},
	)
	m := checkModel{
		Kind:      types.StringValue("http"),
		ServiceID: types.StringUnknown(),
		Interval:  types.Int64Value(60),
		Target:    obj,
	}
	if !m.validate().HasError() {
		t.Fatal("accepted HEAD and keyword")
	}
}

func TestReadRotationWarning(t *testing.T) {
	a := newContract(t)
	ctx := t.Context()
	api, err := client.New(os.Getenv("COTTO_ENDPOINT"), os.Getenv("COTTO_API_TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	var existing checkDTO
	if err := api.Do(ctx, "POST", "status/checks", fields{"statusPageId": pageID, "kind": "alerts", "name": "API"}, &existing); err != nil {
		t.Fatal(err)
	}
	r := &checkResource{baseResource{api: api, collection: "checks"}}
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	state := tfsdk.State{Schema: schema.Schema}
	prior := existing.model(ctx, &schema.Diagnostics)
	prior.Hook = types.StringPointerValue(existing.Hook)
	if d := state.Set(ctx, prior); d.HasError() {
		t.Fatal(d)
	}
	a.externalRotation()
	resp := resource.ReadResponse{State: state}
	r.Read(ctx, resource.ReadRequest{State: state}, &resp)
	if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 1 ||
		!strings.Contains(resp.Diagnostics[0].Detail(), "rotate_token_trigger") ||
		strings.Contains(resp.Diagnostics[0].Detail(), *existing.Hook) {
		t.Fatal("expected a safe rotation warning")
	}
	var after checkModel
	if d := resp.State.Get(ctx, &after); d.HasError() || !after.Hook.IsNull() || after.Prefix.Equal(prior.Prefix) {
		t.Fatal("stale credential after refresh")
	}
}
