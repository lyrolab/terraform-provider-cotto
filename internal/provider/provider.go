package provider

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/lyrolab/terraform-provider-cotto/internal/client"
)

type cottoProvider struct{ version string }

func New(version string) func() provider.Provider {
	return func() provider.Provider { return &cottoProvider{version: version} }
}

func (p *cottoProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "cotto"
	resp.Version = p.version
}

var uuidPattern = regexp.MustCompile("(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
var uuidValidators = []validator.String{stringvalidator.RegexMatches(uuidPattern, "must be a UUID")}

func (*cottoProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{Attributes: map[string]schema.Attribute{
		"endpoint": schema.StringAttribute{
			Optional:    true,
			Description: "Cotto origin. Defaults to COTTO_ENDPOINT or https://app.cotto.io.",
		},
		"api_token": schema.StringAttribute{
			Optional:    true,
			Sensitive:   true,
			Description: "Cotto API token. Defaults to COTTO_API_TOKEN.",
		},
		"organization_id": schema.StringAttribute{
			Optional:    true,
			Validators:  uuidValidators,
			Description: "Verify the token organization and both status scopes before use.",
		},
	}}
}

func (*cottoProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config struct {
		Endpoint     types.String `tfsdk:"endpoint"`
		Token        types.String `tfsdk:"api_token"`
		Organization types.String `tfsdk:"organization_id"`
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Endpoint.IsUnknown() || config.Token.IsUnknown() || config.Organization.IsUnknown() {
		resp.Diagnostics.AddError(
			"Unknown Cotto configuration",
			"The endpoint, token and organization must be known before configuring Cotto.",
		)
		return
	}
	endpoint := config.Endpoint.ValueString()
	if config.Endpoint.IsNull() {
		endpoint = os.Getenv("COTTO_ENDPOINT")
	}
	if endpoint == "" {
		endpoint = "https://app.cotto.io"
	}
	token := config.Token.ValueString()
	if config.Token.IsNull() {
		token = os.Getenv("COTTO_API_TOKEN")
	}
	api, err := client.New(endpoint, token)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Cotto configuration", err.Error())
		return
	}
	if !config.Organization.IsNull() {
		var identity struct {
			Organization string   `json:"organizationId"`
			Scopes       []string `json:"scopes"`
		}
		if err := api.Do(ctx, "GET", "token", nil, &identity); err != nil {
			resp.Diagnostics.AddError("Cannot verify Cotto token", err.Error())
			return
		}
		if identity.Organization == "" || !strings.EqualFold(config.Organization.ValueString(), identity.Organization) {
			resp.Diagnostics.AddError(
				"Cotto organization mismatch",
				"Use a token belonging to the configured organization_id.",
			)
			return
		}
		if !slices.Contains(identity.Scopes, "status:read") || !slices.Contains(identity.Scopes, "status:write") {
			resp.Diagnostics.AddError("Missing Cotto scopes", "The token must grant both status:read and status:write.")
			return
		}
	}
	resp.ResourceData = api
}

func (*cottoProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		func() resource.Resource { return &pageResource{baseResource{collection: "pages"}} },
		func() resource.Resource { return &serviceResource{baseResource{collection: "services"}} },
		func() resource.Resource { return &checkResource{baseResource{collection: "checks"}} },
	}
}

func (*cottoProvider) DataSources(context.Context) []func() datasource.DataSource { return nil }
