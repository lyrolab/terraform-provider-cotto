# Terraform provider for Cotto

Manage [Cotto](https://cotto.io) status pages, services and checks. The provider source is `registry.terraform.io/lyrolab/cotto`. Install the release from a [filesystem mirror](#install-from-a-filesystem-mirror).

## Configure Cotto

Set `COTTO_API_TOKEN` to an organization API token with both `status:read` and `status:write`. Supply the token through your secret manager. The sensitive `api_token` argument takes precedence over the environment variable.

The provider uses `https://app.cotto.io` by default. Override it with `COTTO_ENDPOINT` or the `endpoint` argument, which takes precedence. Give the origin without `/api/v1`. Use HTTPS for remote endpoints.

Set the optional `organization_id` to pin the token to an organization. When pinned, the provider calls `GET /api/v1/token` before using the status API. An organization mismatch, a missing scope or a failed identity check stops configuration.

Replace the example organization UUID, status page slug and probe URL with your own values.

```hcl
terraform {
  required_providers {
    cotto = {
      source  = "lyrolab/cotto"
      version = "0.1.0"
    }
  }
}

provider "cotto" {
  organization_id = "11111111-1111-4111-8111-111111111111"
}

resource "cotto_status_page" "example" {
  name = "Example"
  slug = "example"
}

resource "cotto_status_service" "api" {
  status_page_id = cotto_status_page.example.id
  name           = "API"
}

resource "cotto_status_check" "alerts" {
  status_page_id = cotto_status_page.example.id
  service_id     = cotto_status_service.api.id
  kind           = "alerts"
  name           = "API alerts"
}

resource "cotto_status_check" "http" {
  status_page_id = cotto_status_page.example.id
  service_id     = cotto_status_service.api.id
  kind           = "http"
  interval_sec   = 300

  http_target = {
    url                  = "https://app.example.test/health"
    expected_statuses    = [200]
    keyword              = "ok"
    latency_threshold_ms = 1500
  }
}
```

## Resources

Each resource exports its UUID as `id`.

- **cotto_status_page** requires `name` and `slug`. Use lowercase letters and digits with single hyphens between words. The defaults are `description = ""`, `published = false` and `show_uptime_bars = true`.
- **cotto_status_service** requires `status_page_id` and `name`. The description defaults to an empty string. Set `manual_state` to `operational` (default), `maintenance`, `degraded`, `partial_outage` or `major_outage`. Changing the page replaces the service.
- **cotto_status_check** requires `status_page_id` and `kind`. Changing either replaces the check. Checks default to `enabled = true` and `automation_mode = "alert_only"`. The other modes are `flip_state` and `auto_publish` for service-bound checks.

| Kind | Required settings | Service changes | Failure threshold |
| --- | --- | --- | --- |
| `alerts` | `name` | Optional `service_id` can be set, changed or removed in place | Omit. Only `alert_only` is supported |
| `webhook` | `service_id` | Replace | 1–100, default 3 |
| `http` | `service_id`, `interval_sec`, `http_target` | Replace | 1–100, default 3 |
| `heartbeat` | `service_id`, `interval_sec`, `grace_sec` | Replace | Fixed at 1 |

Use `interval_sec` from 30 to 604800 seconds, subject to your Cotto plan. Heartbeat grace periods range from 0 to 604800 seconds. Only alerts accept a name. Only HTTP checks accept an `http_target` object.

An HTTP target requires a `url` and an ordered `expected_statuses` list of 1–50 unique integers from 200 to 599. The `method` defaults to `GET`. Use `HEAD` only without a `keyword`. Optional `latency_threshold_ms` ranges from 1 to 8000.

If Cotto defers deletion of a check, wait for active maintenance and incident reconciliation to finish, then retry the operation.

## Import and rotate credentials

Import an existing resource by UUID after declaring it in your configuration.

```sh
terraform import cotto_status_page.example "$PAGE_ID"
terraform import cotto_status_service.api "$SERVICE_ID"
terraform import cotto_status_check.alerts "$CHECK_ID"
```

Cotto returns a hook URL only when it creates or rotates a credential. For alerts, webhook and heartbeat checks, Terraform retains the sensitive `hook_url` while the remote `credential_prefix` matches. Import sets the prefix and leaves the URL null. An external rotation clears the saved URL with a warning. HTTP checks have neither a credential nor a rotation trigger.

To issue a new credential, change `rotate_token_trigger` on an existing check, for example by setting it to `"rotation-1"`. Use a stable, non-secret value. Adding, changing or removing it rotates the credential on apply. The trigger stays in Terraform. Update senders to use the new URL, as rotation invalidates the previous one.

**Protect state and saved plans.** Terraform's sensitive flag hides values in normal CLI output. Anyone who can read the state can recover the URL.

## Install from a filesystem mirror

After a release is published, download both ZIP files and `SHA256SUMS` from the [same GitHub release](https://github.com/lyrolab/terraform-provider-cotto/releases). The following example uses version 0.1.0. Run it in the Terraform configuration directory with the three files present.

```sh
set -eu
shasum -a 256 -c SHA256SUMS
mirror="$PWD/mirror"
dest="$mirror/registry.terraform.io/lyrolab/cotto"
mkdir -p "$dest"
cp terraform-provider-cotto_0.1.0_linux_amd64.zip "$dest/"
cp terraform-provider-cotto_0.1.0_darwin_arm64.zip "$dest/"

export TF_CLI_CONFIG_FILE="$PWD/cotto.tfrc"
cat > "$TF_CLI_CONFIG_FILE" <<CONFIG
provider_installation {
  filesystem_mirror {
    path    = "$mirror"
    include = ["registry.terraform.io/lyrolab/cotto"]
  }
  direct {
    exclude = ["registry.terraform.io/lyrolab/cotto"]
  }
}
CONFIG

terraform providers lock -fs-mirror="$mirror" \
  -platform=linux_amd64 -platform=darwin_arm64 registry.terraform.io/lyrolab/cotto
terraform init -input=false -lockfile=readonly
terraform validate
```

Commit `.terraform.lock.hcl` with your configuration. Keep the mirror and CLI configuration available wherever Terraform runs.

## Development

Use Go 1.24 or later and Terraform CLI. The acceptance suite runs an in-process Cotto API fixture and needs no live credentials.

```sh
go vet ./...
golangci-lint run
go test -race ./...
TF_ACC=1 go test -v ./...
```
