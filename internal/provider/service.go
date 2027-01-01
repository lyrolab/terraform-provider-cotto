package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type serviceResource struct{ baseResource }
type serviceModel struct {
	ID          types.String `tfsdk:"id"`
	PageID      types.String `tfsdk:"status_page_id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	ManualState types.String `tfsdk:"manual_state"`
}

type serviceDTO struct {
	ID          string `json:"id,omitempty"`
	PageID      string `json:"statusPageId,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	ManualState string `json:"manualState"`
}

func (s serviceDTO) model() serviceModel {
	return serviceModel{
		ID:          types.StringValue(s.ID),
		PageID:      types.StringValue(s.PageID),
		Name:        types.StringValue(s.Name),
		Description: types.StringValue(s.Description),
		ManualState: types.StringValue(s.ManualState),
	}
}

func (*serviceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_status_service"
}

func (*serviceResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	a := namedAttributes()
	a["status_page_id"] = pageIDAttribute()
	a["manual_state"] = schema.StringAttribute{
		Optional: true,
		Computed: true,
		Default:  stringdefault.StaticString("operational"),
		Validators: []validator.String{
			stringvalidator.OneOf("operational", "maintenance", "degraded", "partial_outage", "major_outage"),
		},
	}
	resp.Schema = schema.Schema{Attributes: a}
}

func (r *serviceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, "POST", req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *serviceResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.write(ctx, "PATCH", req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *serviceResource) write(
	ctx context.Context,
	method string,
	plan tfsdk.Plan,
	state *tfsdk.State,
	d *diag.Diagnostics,
) {
	var m serviceModel
	d.Append(plan.Get(ctx, &m)...)
	in := serviceDTO{
		Name:        m.Name.ValueString(),
		Description: m.Description.ValueString(),
		ManualState: m.ManualState.ValueString(),
	}
	if method == "POST" {
		in.PageID = m.PageID.ValueString()
	}
	var out serviceDTO
	if r.request(ctx, method, m.ID.ValueString(), in, &out, d) {
		save(ctx, state, d, out.ID, out.model())
	}
}

func (r *serviceResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serviceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	var out serviceDTO
	if r.read(ctx, m.ID.ValueString(), &out, resp) {
		save(ctx, &resp.State, &resp.Diagnostics, out.ID, out.model())
	}
}
