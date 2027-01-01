package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type pageResource struct{ baseResource }

type pageModel struct {
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	Slug           types.String `tfsdk:"slug"`
	Description    types.String `tfsdk:"description"`
	Published      types.Bool   `tfsdk:"published"`
	ShowUptimeBars types.Bool   `tfsdk:"show_uptime_bars"`
}

type pageDTO struct {
	ID             string `json:"id,omitempty"`
	Name           string `json:"name"`
	Slug           string `json:"slug"`
	Description    string `json:"description"`
	Published      bool   `json:"published"`
	ShowUptimeBars bool   `json:"showUptimeBars"`
}

func (p pageDTO) model() pageModel {
	return pageModel{
		ID:             types.StringValue(p.ID),
		Name:           types.StringValue(p.Name),
		Slug:           types.StringValue(p.Slug),
		Description:    types.StringValue(p.Description),
		Published:      types.BoolValue(p.Published),
		ShowUptimeBars: types.BoolValue(p.ShowUptimeBars),
	}
}

func (*pageResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_page"
}

func (*pageResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	a := namedAttributes()
	a["slug"] = schema.StringAttribute{
		Required: true,
		Validators: []validator.String{
			stringvalidator.LengthAtMost(80),
			stringvalidator.RegexMatches(
				regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$"),
				"use lowercase letters and digits separated by single hyphens",
			),
		},
	}
	a["published"] = defaultBool(false)
	a["show_uptime_bars"] = defaultBool(true)
	resp.Schema = schema.Schema{Attributes: a}
}

func (r *pageResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, "POST", req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *pageResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, "PATCH", req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *pageResource) write(
	ctx context.Context,
	method string,
	plan tfsdk.Plan,
	state *tfsdk.State,
	d *diag.Diagnostics,
) {
	var m pageModel
	d.Append(plan.Get(ctx, &m)...)
	in := pageDTO{
		Name:           m.Name.ValueString(),
		Slug:           m.Slug.ValueString(),
		Description:    m.Description.ValueString(),
		Published:      m.Published.ValueBool(),
		ShowUptimeBars: m.ShowUptimeBars.ValueBool(),
	}
	var out pageDTO
	if r.request(ctx, method, m.ID.ValueString(), in, &out, d) {
		save(ctx, state, d, out.ID, out.model())
	}
}

func (r *pageResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m pageModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	var out pageDTO
	if r.read(ctx, m.ID.ValueString(), &out, resp) {
		save(ctx, &resp.State, &resp.Diagnostics, out.ID, out.model())
	}
}
