package provider

import (
	"context"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/lyrolab/terraform-provider-cotto/internal/client"
)

type baseResource struct {
	api        *client.Client
	collection string
}

func (r *baseResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	var ok bool
	r.api, ok = req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider configuration", "Expected a Cotto API client.")
	}
}

func (r *baseResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "Import using the resource UUID.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *baseResource) request(ctx context.Context, method, id string, input, output any, d *diag.Diagnostics) bool {
	if d.HasError() {
		return false
	}
	route := "status/" + r.collection
	if id != "" {
		route += "/" + id
	}
	if err := r.api.Do(ctx, method, route, input, output); err != nil {
		d.AddError("Cotto "+method+" "+r.collection+" failed", err.Error())
		return false
	}
	return true
}

func (r *baseResource) read(ctx context.Context, id string, out any, resp *resource.ReadResponse) bool {
	if resp.Diagnostics.HasError() {
		return false
	}
	err := r.api.Do(ctx, "GET", "status/"+r.collection+"/"+id, nil, out)
	if client.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return false
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read Cotto "+r.collection, err.Error())
		return false
	}
	return true
}

func (r *baseResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id string
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.Do(ctx, "DELETE", "status/"+r.collection+"/"+id, nil, nil)
	if client.IsDeletionDeferred(err) {
		resp.Diagnostics.AddError(
			"Cotto check deletion deferred",
			"Active maintenance or incident reconciliation is still pending. Retry deletion after maintenance ends and reconciliation settles.",
		)
	} else if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Could not delete Cotto "+r.collection, err.Error())
	}
}

func idAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Computed:      true,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

func pageIDAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Required:      true,
		Validators:    uuidValidators,
		PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
}

func defaultBool(value bool) schema.BoolAttribute {
	return schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(value)}
}

func namedAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": idAttribute(),
		"name": schema.StringAttribute{
			Required: true,
			Validators: []validator.String{
				stringvalidator.LengthAtMost(120),
				stringvalidator.RegexMatches(regexp.MustCompile(`\S`), "must contain a non-space character"),
			},
		},
		"description": schema.StringAttribute{
			Optional:   true,
			Computed:   true,
			Default:    stringdefault.StaticString(""),
			Validators: []validator.String{stringvalidator.LengthAtMost(500)},
		},
	}
}

func save(ctx context.Context, state *tfsdk.State, d *diag.Diagnostics, id string, model any) {
	if d.HasError() {
		return
	}
	if !uuidPattern.MatchString(id) {
		d.AddError("Invalid Cotto response", "A resource UUID was expected.")
		return
	}
	d.Append(state.Set(ctx, model)...)
}
