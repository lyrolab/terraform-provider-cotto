package provider

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/lyrolab/terraform-provider-cotto/internal/client"
)

const (
	pageAddr       = "cotto_status_page.example"
	serviceAddr    = "cotto_status_service.api"
	checkAddr      = "cotto_status_check.example"
	providerConfig = `provider "cotto" {
 organization_id = "` + orgID + `"
}
`
	pageConfig = providerConfig + `resource "cotto_status_page" "example" {
 name = "Example"
 slug = "example"
}
resource "cotto_status_service" "api" {
 status_page_id = cotto_status_page.example.id
 name = "API"
}
`
)

func (a *contract) test(steps ...resource.TestStep) {
	a.t.Helper()
	resource.Test(a.t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"cotto": providerserver.NewProtocol6WithError(New("test")()),
		},
		Steps: steps,
		CheckDestroy: func(_ *terraform.State) error {
			a.mu.Lock()
			defer a.mu.Unlock()
			if len(a.rows) != 0 {
				return fmt.Errorf("%d resources remain", len(a.rows))
			}
			return nil
		},
	})
}

func TestAccPageService(t *testing.T) {
	a := newContract(t)
	updated := strings.NewReplacer(`name = "Example"`, `name = "Acme"
 description = "Public status"
 published = true
 show_uptime_bars = false`, `name = "API"`, `name = "App"
 description = "Application"
 manual_state = "maintenance"`).Replace(pageConfig)
	a.test(
		resource.TestStep{Config: pageConfig, Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr(pageAddr, "published", "false"),
			resource.TestCheckResourceAttr(pageAddr, "show_uptime_bars", "true"),
			resource.TestCheckResourceAttr(serviceAddr, "manual_state", "operational"),
			resource.TestCheckResourceAttrPair(serviceAddr, "status_page_id", pageAddr, "id"),
		)},
		resource.TestStep{Config: updated, Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr(pageAddr, "published", "true"),
			resource.TestCheckResourceAttr(serviceAddr, "manual_state", "maintenance"),
		)},
		resource.TestStep{ResourceName: pageAddr, ImportState: true, ImportStateVerify: true},
		resource.TestStep{ResourceName: serviceAddr, ImportState: true, ImportStateVerify: true},
		resource.TestStep{Config: pageConfig},
	)
}

func TestAccIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, org string
		scopes    []string
		want      string
	}{
		{"organization", pageID, []string{"status:read", "status:write"}, "Cotto organization mismatch"},
		{"read", orgID, []string{"status:write"}, "Missing Cotto scopes"},
		{"write", orgID, []string{"status:read"}, "Missing Cotto scopes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newContract(t)
			a.scopes = tc.scopes
			a.test(
				resource.TestStep{
					Config:      strings.ReplaceAll(pageConfig, orgID, tc.org),
					ExpectError: regexp.MustCompile(tc.want),
				},
			)
		})
	}
}

func checkConfig(kind, service, settings string) string {
	config := providerConfig + fmt.Sprintf(`resource "cotto_status_check" "example" {
 status_page_id = %q
 kind = %q
`, pageID, kind)
	if service != "" {
		config += fmt.Sprintf(" service_id = %q\n", service)
	}
	return config + settings + "\n}\n"
}

const targetConfig = `interval_sec = 60
 http_target = {
  url = "https://app.example.test/health"
  expected_statuses = [204, 200]
  keyword = "ok"
  latency_threshold_ms = 250
 }`

func TestAccCheck(t *testing.T) {
	for _, kind := range []string{"alerts", "webhook", "heartbeat", "http"} {
		t.Run(kind, func(t *testing.T) {
			a := newContract(t)
			settings := map[string]string{"alerts": `name = "API"`, "heartbeat": "interval_sec = 60\n grace_sec = 0", "http": targetConfig}[kind]
			checks := []resource.TestCheckFunc{resource.TestCheckResourceAttr(checkAddr, "enabled", "true")}
			if kind == "http" {
				checks = append(
					checks,
					resource.TestCheckNoResourceAttr(checkAddr, "hook_url"),
					resource.TestCheckNoResourceAttr(checkAddr, "credential_prefix"),
					resource.TestCheckResourceAttr(checkAddr, "http_target.method", "GET"),
					resource.TestCheckResourceAttr(checkAddr, "http_target.expected_statuses.0", "204"),
					resource.TestCheckResourceAttr(checkAddr, "http_target.latency_threshold_ms", "250"),
				)
			} else {
				checks = append(checks, resource.TestCheckResourceAttrSet(checkAddr, "hook_url"), resource.TestCheckResourceAttr(checkAddr, "credential_prefix", "example-1"))
			}
			if kind == "heartbeat" {
				checks = append(checks, resource.TestCheckResourceAttr(checkAddr, "failure_threshold", "1"))
			}
			updated := settings + "\n enabled = false"
			if kind != "alerts" {
				updated += "\n automation_mode = \"flip_state\""
			}
			if kind == "http" || kind == "webhook" {
				updated += "\n failure_threshold = 5"
			}
			if kind == "http" {
				updated = strings.Replace(updated, `keyword = "ok"`, `method = "HEAD"`, 1)
			}
			action := plancheck.ResourceActionReplace
			if kind == "alerts" {
				action = plancheck.ResourceActionUpdate
			}
			plans := []plancheck.PlanCheck{plancheck.ExpectResourceAction(checkAddr, action)}
			if kind != "alerts" {
				plans = append(
					plans,
					plancheck.ExpectUnknownValue(checkAddr, tfjsonpath.New("hook_url")),
					plancheck.ExpectUnknownValue(checkAddr, tfjsonpath.New("credential_prefix")),
				)
			}
			steps := []resource.TestStep{
				{Config: checkConfig(kind, serviceID, settings), Check: resource.ComposeTestCheckFunc(checks...)},
				{
					Config: checkConfig(kind, serviceID, updated),
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PreApply: []plancheck.PlanCheck{
							plancheck.ExpectResourceAction(checkAddr, plancheck.ResourceActionUpdate),
						},
					},
					Check: resource.TestCheckResourceAttr(checkAddr, "enabled", "false"),
				},
				{
					Config:           checkConfig(kind, orgID, updated),
					ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: plans},
					Check:            resource.TestCheckResourceAttr(checkAddr, "service_id", orgID),
				},
			}
			if kind == "alerts" {
				steps = append(
					steps,
					resource.TestStep{
						Config: checkConfig(kind, "", updated),
						Check: resource.ComposeTestCheckFunc(
							resource.TestCheckNoResourceAttr(checkAddr, "service_id"),
							resource.TestCheckResourceAttr(checkAddr, "credential_prefix", "example-1"),
							resource.TestCheckResourceAttrSet(checkAddr, "hook_url"),
						),
					},
				)
			}
			a.test(steps...)
		})
	}
}

func TestAccInvalidTarget(t *testing.T) {
	a := newContract(t)
	var steps []resource.TestStep
	for _, tc := range [][3]string{
		{"keyword =", "method = \"HEAD\"\n keyword =", "HEAD requests cannot check a keyword"},
		{"204, 200", "200, 200", "(?i)(unique|duplicate)"},
		{"250", "8001", "8000"},
	} {
		steps = append(
			steps,
			resource.TestStep{
				Config:      checkConfig("http", serviceID, strings.Replace(targetConfig, tc[0], tc[1], 1)),
				ExpectError: regexp.MustCompile(tc[2]),
			},
		)
	}
	a.test(steps...)
}

func TestAccCredential(t *testing.T) {
	a := newContract(t)
	api, err := client.New(os.Getenv("COTTO_ENDPOINT"), os.Getenv("COTTO_API_TOKEN"))
	if err != nil {
		t.Fatal(err)
	}
	var existing checkDTO
	if err := api.Do(t.Context(), "POST", "status/checks", fields{"statusPageId": pageID, "kind": "alerts", "name": "API"}, &existing); err != nil {
		t.Fatal(err)
	}
	base := checkConfig("alerts", "", `name = "API"`)
	rotated := checkConfig("alerts", "", `name = "API"
 rotate_token_trigger = "first"`)
	a.test(
		resource.TestStep{
			Config:             base,
			ResourceName:       checkAddr,
			ImportState:        true,
			ImportStateId:      existing.ID,
			ImportStatePersist: true,
			ImportStateCheck: func(states []*terraform.InstanceState) error {
				if len(states) != 1 || states[0].Attributes["hook_url"] != "" ||
					states[0].Attributes["credential_prefix"] != "example-1" {
					return fmt.Errorf("incorrect imported credential metadata")
				}
				return nil
			},
		},
		resource.TestStep{Config: base, Check: resource.TestCheckNoResourceAttr(checkAddr, "hook_url")},
		resource.TestStep{Config: rotated, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
			plancheck.ExpectUnknownValue(checkAddr, tfjsonpath.New("hook_url")),
			plancheck.ExpectUnknownValue(checkAddr, tfjsonpath.New("credential_prefix")),
		}}, Check: resource.ComposeTestCheckFunc(resource.TestCheckResourceAttrSet(checkAddr, "hook_url"), resource.TestCheckResourceAttr(checkAddr, "credential_prefix", "example-2"))},
		resource.TestStep{
			Config:    rotated,
			PreConfig: a.externalRotation,
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckNoResourceAttr(checkAddr, "hook_url"),
				resource.TestCheckResourceAttr(checkAddr, "credential_prefix", "example-3"),
			),
		},
		resource.TestStep{
			Config: strings.Replace(rotated, "first", "next", 1),
			Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttrSet(checkAddr, "hook_url"),
				resource.TestCheckResourceAttr(checkAddr, "credential_prefix", "example-4"),
			),
		},
	)
	if a.patches != 0 {
		t.Error("rotation sent a settings patch")
	}
}

func TestAccDeferredDeletion(t *testing.T) {
	a := newContract(t)
	a.deferDelete = true
	config := checkConfig("webhook", serviceID, "")
	a.test(
		resource.TestStep{Config: config},
		resource.TestStep{
			Config:      config,
			Destroy:     true,
			ExpectError: regexp.MustCompile(`(?s)Cotto check deletion deferred.*Retry\s+deletion`),
		},
	)
}

func TestAccMissingToken(t *testing.T) {
	a := newContract(t)
	t.Setenv("COTTO_API_TOKEN", "")
	a.test(resource.TestStep{Config: pageConfig, ExpectError: regexp.MustCompile("COTTO_API_TOKEN")})
}

func TestAccMissingCheck(t *testing.T) {
	a := newContract(t)
	config := checkConfig("webhook", serviceID, "")
	a.test(resource.TestStep{Config: config}, resource.TestStep{
		Config: config,
		PreConfig: func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			clear(a.rows)
		},
		ConfigPlanChecks: resource.ConfigPlanChecks{
			PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(checkAddr, plancheck.ResourceActionCreate)},
		},
		Check: resource.TestCheckResourceAttr(checkAddr, "credential_prefix", "example-2"),
	})
}

func TestAccUpdateAndRotate(t *testing.T) {
	a := newContract(t)
	base := checkConfig("heartbeat", serviceID, "interval_sec = 120\n grace_sec = 5")
	updated := checkConfig(
		"heartbeat",
		serviceID,
		"interval_sec = 300\n grace_sec = 15\n rotate_token_trigger = \"example\"",
	)
	a.test(resource.TestStep{Config: base}, resource.TestStep{
		Config: updated,
		Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttr(checkAddr, "interval_sec", "300"),
			resource.TestCheckResourceAttr(checkAddr, "credential_prefix", "example-2"),
			resource.TestCheckResourceAttrSet(checkAddr, "hook_url"),
		),
	})
}

func TestAccRateLimitedIdentity(t *testing.T) {
	a := newContract(t)
	a.rateLimitToken = true
	config := pageConfig + `
resource "cotto_status_check" "example" {
 status_page_id = cotto_status_page.example.id
 service_id = cotto_status_service.api.id
 kind = "webhook"
}
`
	a.test(resource.TestStep{
		Config: config,
		Check: resource.ComposeTestCheckFunc(
			resource.TestCheckResourceAttrPair(checkAddr, "status_page_id", pageAddr, "id"),
			resource.TestCheckResourceAttrPair(checkAddr, "service_id", serviceAddr, "id"),
			resource.TestCheckResourceAttrSet(checkAddr, "hook_url"),
		),
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.rateLimitToken {
		t.Error("organization pin did not verify token")
	}
}
