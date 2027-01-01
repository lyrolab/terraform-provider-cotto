package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type checkResource struct{ baseResource }

type checkModel struct {
	ID        types.String `tfsdk:"id"`
	PageID    types.String `tfsdk:"status_page_id"`
	Kind      types.String `tfsdk:"kind"`
	Name      types.String `tfsdk:"name"`
	ServiceID types.String `tfsdk:"service_id"`
	Enabled   types.Bool   `tfsdk:"enabled"`
	Mode      types.String `tfsdk:"automation_mode"`
	Threshold types.Int64  `tfsdk:"failure_threshold"`
	Interval  types.Int64  `tfsdk:"interval_sec"`
	Grace     types.Int64  `tfsdk:"grace_sec"`
	Target    types.Object `tfsdk:"http_target"`
	Trigger   types.String `tfsdk:"rotate_token_trigger"`
	Prefix    types.String `tfsdk:"credential_prefix"`
	Hook      types.String `tfsdk:"hook_url"`
}

func (*checkResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_check"
}

func replaceService(
	ctx context.Context,
	req planmodifier.StringRequest,
	resp *stringplanmodifier.RequiresReplaceIfFuncResponse,
) {
	var kind types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("kind"), &kind)...)
	resp.RequiresReplace = kind.ValueString() != "alerts"
}

func boundedInt(minimum, maximum int64) schema.Int64Attribute {
	return schema.Int64Attribute{
		Optional:   true,
		Validators: []validator.Int64{int64validator.Between(minimum, maximum)},
	}
}

func (*checkResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	threshold := boundedInt(1, 100)
	threshold.Computed = true
	const replacement = "Only alerts can move between services without replacement."
	resp.Schema = schema.Schema{Attributes: map[string]schema.Attribute{
		"id":             idAttribute(),
		"status_page_id": pageIDAttribute(),
		"kind": schema.StringAttribute{
			Required:      true,
			Validators:    []validator.String{stringvalidator.OneOf("alerts", "webhook", "http", "heartbeat")},
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"name": schema.StringAttribute{
			Optional: true,
			Validators: []validator.String{
				stringvalidator.LengthAtMost(80),
				stringvalidator.RegexMatches(
					regexp.MustCompile(`^\S([\s\S]*\S)?$`),
					"use a non-empty name without leading or trailing whitespace",
				),
			},
		},
		"service_id": schema.StringAttribute{
			Optional:   true,
			Validators: uuidValidators,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplaceIf(replaceService, replacement, replacement),
			},
		},
		"enabled": defaultBool(true),
		"automation_mode": schema.StringAttribute{
			Optional:   true,
			Computed:   true,
			Default:    stringdefault.StaticString("alert_only"),
			Validators: []validator.String{stringvalidator.OneOf("alert_only", "flip_state", "auto_publish")},
		},
		"failure_threshold": threshold,
		"interval_sec":      boundedInt(30, 604800),
		"grace_sec":         boundedInt(0, 604800),
		"http_target": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"url": schema.StringAttribute{
				Required:   true,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 2048)},
			},
			"method": schema.StringAttribute{
				Optional:   true,
				Computed:   true,
				Default:    stringdefault.StaticString("GET"),
				Validators: []validator.String{stringvalidator.OneOf("GET", "HEAD")},
			},
			"expected_statuses": schema.ListAttribute{
				Required:    true,
				ElementType: types.Int64Type,
				Validators: []validator.List{
					listvalidator.SizeBetween(1, 50),
					listvalidator.NoNullValues(),
					listvalidator.UniqueValues(),
					listvalidator.ValueInt64sAre(int64validator.Between(200, 599)),
				},
			},
			"keyword": schema.StringAttribute{
				Optional:   true,
				Validators: []validator.String{stringvalidator.LengthBetween(1, 512)},
			},
			"latency_threshold_ms": boundedInt(1, 8000),
		}},
		"rotate_token_trigger": schema.StringAttribute{
			Optional:    true,
			Description: "Changing this value rotates the credential. The value stays in Terraform.",
		},
		"credential_prefix": schema.StringAttribute{Computed: true},
		"hook_url":          schema.StringAttribute{Computed: true, Sensitive: true},
	}}
}

func (*checkResource) ValidateConfig(
	ctx context.Context,
	req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse,
) {
	var m checkModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(m.validate()...)
	}
}

func (m checkModel) validate() diag.Diagnostics {
	var d diag.Diagnostics
	if m.Kind.IsUnknown() || m.Kind.IsNull() {
		return d
	}
	kind := m.Kind.ValueString()
	alerts, http, heartbeat := kind == "alerts", kind == "http", kind == "heartbeat"
	field := func(key string, value attr.Value, required, allowed bool) {
		if value.IsUnknown() {
			return
		}
		if required && value.IsNull() {
			d.AddAttributeError(path.Root(key), "Missing check setting", key+" is required for "+kind+" checks.")
		}
		if !allowed && !value.IsNull() {
			d.AddAttributeError(path.Root(key), "Unsupported check setting", key+" is not allowed for "+kind+" checks.")
		}
	}
	field("name", m.Name, alerts, alerts)
	field("service_id", m.ServiceID, !alerts, true)
	field("interval_sec", m.Interval, http || heartbeat, http || heartbeat)
	field("grace_sec", m.Grace, heartbeat, heartbeat)
	field("http_target", m.Target, http, http)
	field("rotate_token_trigger", m.Trigger, false, !http)
	field("failure_threshold", m.Threshold, false, !alerts)
	if alerts && !m.Mode.IsNull() && !m.Mode.IsUnknown() && m.Mode.ValueString() != "alert_only" {
		d.AddAttributeError(path.Root("automation_mode"), "Invalid automation mode", "Alerts require alert_only.")
	}
	if heartbeat && !m.Threshold.IsNull() && !m.Threshold.IsUnknown() && m.Threshold.ValueInt64() != 1 {
		d.AddAttributeError(
			path.Root("failure_threshold"),
			"Invalid failure threshold",
			"Heartbeat checks require a failure threshold of 1.",
		)
	}
	if http && !m.Target.IsNull() && !m.Target.IsUnknown() {
		a := m.Target.Attributes()
		if a["method"].Equal(types.StringValue("HEAD")) && !a["keyword"].IsNull() && !a["keyword"].IsUnknown() {
			d.AddAttributeError(
				path.Root("http_target").AtName("keyword"),
				"Invalid HTTP target",
				"HEAD requests cannot check a keyword.",
			)
		}
	}
	return d
}

func (*checkResource) ModifyPlan(
	ctx context.Context,
	req resource.ModifyPlanRequest,
	resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan, prior checkModel
	var threshold types.Int64
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("failure_threshold"), &threshold)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if threshold.IsNull() && !plan.Kind.IsUnknown() {
		value := int64(3)
		if plan.Kind.ValueString() == "heartbeat" {
			value = 1
		}
		plan.Threshold = types.Int64Value(value)
	}
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
		replace := !plan.PageID.Equal(prior.PageID) || !plan.Kind.Equal(prior.Kind) ||
			(plan.Kind.ValueString() != "alerts" && !plan.ServiceID.Equal(prior.ServiceID))
		if replace || !plan.Trigger.Equal(prior.Trigger) {
			plan.Hook, plan.Prefix = types.StringUnknown(), types.StringUnknown()
		} else {
			plan.Hook, plan.Prefix = prior.Hook, prior.Prefix
		}
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}
