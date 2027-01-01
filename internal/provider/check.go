package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

type httpTarget struct {
	URL      string  `json:"url"`
	Method   string  `json:"method"`
	Statuses []int64 `json:"expectedStatuses"`
	Keyword  *string `json:"keyword,omitempty"`
	Latency  *int64  `json:"latencyThresholdMs,omitempty"`
}

type targetModel struct {
	URL      types.String `tfsdk:"url"`
	Method   types.String `tfsdk:"method"`
	Statuses types.List   `tfsdk:"expected_statuses"`
	Keyword  types.String `tfsdk:"keyword"`
	Latency  types.Int64  `tfsdk:"latency_threshold_ms"`
}

var targetTypes = map[string]attr.Type{
	"url": types.StringType, "method": types.StringType, "expected_statuses": types.ListType{ElemType: types.Int64Type}, "keyword": types.StringType, "latency_threshold_ms": types.Int64Type,
}

type checkDTO struct {
	ID        string      `json:"id"`
	PageID    string      `json:"statusPageId"`
	Kind      string      `json:"kind"`
	Name      *string     `json:"name"`
	ServiceID *string     `json:"serviceId"`
	Enabled   bool        `json:"enabled"`
	Mode      string      `json:"automationMode"`
	Threshold int64       `json:"failureThreshold"`
	Interval  *int64      `json:"intervalSec"`
	Grace     *int64      `json:"graceSec"`
	Target    *httpTarget `json:"target"`
	Prefix    *string     `json:"credentialPrefix"`
	Hook      *string     `json:"hookUrl"`
}

func (m checkModel) settings(ctx context.Context, d *diag.Diagnostics) map[string]any {
	in := map[string]any{"enabled": m.Enabled.ValueBool(), "automationMode": m.Mode.ValueString()}
	if m.Kind.ValueString() == "alerts" {
		in["name"] = m.Name.ValueString()
		// Explicit null detaches a service, while omission leaves the binding unchanged.
		in["serviceId"] = m.ServiceID.ValueStringPointer()
	} else {
		in["failureThreshold"] = m.Threshold.ValueInt64()
	}
	if !m.Interval.IsNull() {
		in["intervalSec"] = m.Interval.ValueInt64()
	}
	if !m.Grace.IsNull() {
		in["graceSec"] = m.Grace.ValueInt64()
	}
	if !m.Target.IsNull() {
		var t targetModel
		d.Append(m.Target.As(ctx, &t, basetypes.ObjectAsOptions{})...)
		target := httpTarget{
			URL:     t.URL.ValueString(),
			Method:  t.Method.ValueString(),
			Keyword: t.Keyword.ValueStringPointer(),
			Latency: t.Latency.ValueInt64Pointer(),
		}
		d.Append(t.Statuses.ElementsAs(ctx, &target.Statuses, false)...)
		in["target"] = target
	}
	return in
}

func (c checkDTO) model(ctx context.Context, d *diag.Diagnostics) checkModel {
	m := checkModel{
		ID: types.StringValue(c.ID), PageID: types.StringValue(c.PageID), Kind: types.StringValue(c.Kind),
		Name: types.StringPointerValue(c.Name), ServiceID: types.StringPointerValue(c.ServiceID),
		Enabled: types.BoolValue(c.Enabled), Mode: types.StringValue(c.Mode), Threshold: types.Int64Value(c.Threshold),
		Interval: types.Int64PointerValue(c.Interval), Target: types.ObjectNull(targetTypes),
		Prefix: types.StringPointerValue(c.Prefix),
	}
	if c.Kind == "heartbeat" {
		m.Grace = types.Int64PointerValue(c.Grace)
	}
	if t := c.Target; t != nil {
		statuses, ds := types.ListValueFrom(ctx, types.Int64Type, t.Statuses)
		d.Append(ds...)
		obj, ds := types.ObjectValueFrom(ctx, targetTypes, targetModel{
			URL: types.StringValue(t.URL), Method: types.StringValue(t.Method), Statuses: statuses,
			Keyword: types.StringPointerValue(t.Keyword), Latency: types.Int64PointerValue(t.Latency),
		})
		d.Append(ds...)
		m.Target = obj
	}
	return m
}

func (r *checkResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan checkModel
	d := &resp.Diagnostics
	d.Append(req.Plan.Get(ctx, &plan)...)
	if d.HasError() {
		return
	}
	in := plan.settings(ctx, d)
	in["statusPageId"] = plan.PageID.ValueString()
	in["kind"] = plan.Kind.ValueString()
	if !plan.ServiceID.IsNull() {
		in["serviceId"] = plan.ServiceID.ValueString()
	}
	var out checkDTO
	if !r.request(ctx, "POST", "", in, &out, d) {
		return
	}
	m := out.model(ctx, d)
	m.Trigger = plan.Trigger
	if out.Kind != "http" {
		m.Hook = types.StringPointerValue(out.Hook)
	}
	save(ctx, &resp.State, d, out.ID, m)
}

func (m *checkModel) preserveCredential(prior checkModel, d *diag.Diagnostics) {
	m.Trigger = prior.Trigger
	if m.Kind.ValueString() == "http" {
		m.Hook = types.StringNull()
		return
	}
	if prior.Prefix.Equal(m.Prefix) {
		m.Hook = prior.Hook
	} else if !prior.Prefix.IsNull() {
		m.Hook = types.StringNull()
		d.AddWarning("Cotto credential changed outside Terraform", "The stored hook_url is no longer valid and has been cleared. Change rotate_token_trigger to issue a new credential.")
	}
}

func (r *checkResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var prior checkModel
	d := &resp.Diagnostics
	d.Append(req.State.Get(ctx, &prior)...)
	var out checkDTO
	if !r.read(ctx, prior.ID.ValueString(), &out, resp) {
		return
	}
	m := out.model(ctx, d)
	m.preserveCredential(prior, d)
	save(ctx, &resp.State, d, out.ID, m)
}

func (r *checkResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior checkModel
	d := &resp.Diagnostics
	d.Append(req.State.Get(ctx, &prior)...)
	d.Append(req.Plan.Get(ctx, &plan)...)
	if d.HasError() {
		return
	}
	m := prior
	id := prior.ID.ValueString()
	if !plan.Name.Equal(prior.Name) || !plan.ServiceID.Equal(prior.ServiceID) ||
		!plan.Mode.Equal(prior.Mode) || !plan.Enabled.Equal(prior.Enabled) ||
		!plan.Threshold.Equal(prior.Threshold) || !plan.Interval.Equal(prior.Interval) ||
		!plan.Grace.Equal(prior.Grace) || !plan.Target.Equal(prior.Target) {
		var out checkDTO
		if !r.request(ctx, "PATCH", id, plan.settings(ctx, d), &out, d) {
			return
		}
		m = out.model(ctx, d)
		m.preserveCredential(prior, d)
	}
	if !plan.Trigger.Equal(prior.Trigger) {
		var issued checkDTO
		if !r.request(ctx, "POST", id+"/rotate", nil, &issued, d) {
			return
		}
		if issued.ID != id || issued.Hook == nil || *issued.Hook == "" || issued.Prefix == nil || *issued.Prefix == "" {
			d.AddError(
				"Incomplete Cotto rotation",
				"Refresh state and change rotate_token_trigger to issue a new credential.",
			)
			return
		}
		m.Prefix = types.StringPointerValue(issued.Prefix)
		m.Hook = types.StringPointerValue(issued.Hook)
		m.Trigger = plan.Trigger
	}
	save(ctx, &resp.State, d, m.ID.ValueString(), m)
}
