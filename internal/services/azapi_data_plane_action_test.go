package services_test

import (
	"fmt"
	"testing"

	"github.com/Azure/terraform-provider-azapi/internal/acceptance"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

type AzapiDataPlaneActionTest struct{}

func TestAccAzapiDataPlaneAction_keyVaultKeyRotate(t *testing.T) {
	data := acceptance.BuildTestData(t, "azapi_data_plane_action", "test")
	r := AzapiDataPlaneActionTest{}

	data.DataSourceTest(t, []resource.TestStep{
		{
			Config: r.keyVaultKeyRotate(data),
			Check:  resource.TestCheckOutput("rotated", "true"),
		},
	})
}

func TestAccAzapiDataPlaneAction_keyVaultKeySign(t *testing.T) {
	data := acceptance.BuildTestData(t, "azapi_data_plane_action", "test")
	r := AzapiDataPlaneActionTest{}

	data.DataSourceTest(t, []resource.TestStep{
		{
			Config: r.keyVaultKeySign(data),
		},
	})
}

func (r AzapiDataPlaneActionTest) keyVaultKeyTemplate(data acceptance.TestData, keyOperations string) string {
	return fmt.Sprintf(`
data "azapi_client_config" "current" {}

resource "azapi_resource" "resourceGroup" {
  type     = "Microsoft.Resources/resourceGroups@2020-06-01"
  name     = "acctest%[1]s"
  location = "%[2]s"
}

resource "azapi_resource" "vault" {
  type      = "Microsoft.KeyVault/vaults@2023-02-01"
  parent_id = azapi_resource.resourceGroup.id
  name      = "acctest%[1]s"
  location  = azapi_resource.resourceGroup.location
  body = {
    properties = {
      sku = {
        family = "A"
        name   = "standard"
      }
      tenantId                  = data.azapi_client_config.current.tenant_id
      enableRbacAuthorization   = true
      enableSoftDelete          = true
      softDeleteRetentionInDays = 7
      accessPolicies            = []
    }
  }
  response_export_values = ["properties.vaultUri"]
}

resource "azapi_resource" "keyVaultCryptoOfficer" {
  type      = "Microsoft.Authorization/roleAssignments@2022-04-01"
  parent_id = azapi_resource.vault.id
  name      = uuidv5("url", "${azapi_resource.vault.id}|${data.azapi_client_config.current.object_id}|14b46e9e-c2b7-41b4-b07b-48a6ebf60603")
  body = {
    properties = {
      principalId      = data.azapi_client_config.current.object_id
      roleDefinitionId = "/subscriptions/${data.azapi_client_config.current.subscription_id}/providers/Microsoft.Authorization/roleDefinitions/14b46e9e-c2b7-41b4-b07b-48a6ebf60603"
    }
  }
}

resource "azapi_data_plane_resource" "key" {
  type      = "Microsoft.KeyVault/vaults/keys@7.4"
  parent_id = trimsuffix(trimprefix(azapi_resource.vault.output.properties.vaultUri, "https://"), "/")
  name      = "acctest%[1]s"
  body = {
    kty      = "RSA"
    key_size = 2048
    key_ops  = %[3]s
  }
  response_export_values = ["key.kid"]

  retry = {
    error_message_regex  = ["Forbidden", "Unauthorized", "authorization"]
    interval_seconds     = 10
    max_interval_seconds = 60
  }

  depends_on = [azapi_resource.keyVaultCryptoOfficer]
}
`, data.RandomString, data.LocationPrimary, keyOperations)
}

func (r AzapiDataPlaneActionTest) keyVaultKeyRotate(data acceptance.TestData) string {
	return fmt.Sprintf(`
%s

// Save initial key id before rotation in a terraform_data. ignore_changes is required to prevent it from being updated after rotation.
resource "terraform_data" "initial_key" {
  input = azapi_data_plane_resource.key.output.key.kid

  lifecycle {
    ignore_changes = [input]
  }
}

action "azapi_data_plane_action" "test" {
  config {
    type        = "Microsoft.KeyVault/vaults/keys@7.4"
    resource_id = azapi_data_plane_resource.key.id
    action      = "rotate"
  }
}

resource "terraform_data" "rotation" {
  input = terraform_data.initial_key.output

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.azapi_data_plane_action.test]
    }
  }
}

data "azapi_data_plane_resource" "rotated_key" {
  type                   = azapi_data_plane_resource.key.type
  parent_id              = azapi_data_plane_resource.key.parent_id
  name                   = azapi_data_plane_resource.key.name
  response_export_values = ["key.kid"]

  depends_on = [terraform_data.rotation]
}

output "rotated" {
  value = terraform_data.initial_key.output != data.azapi_data_plane_resource.rotated_key.output.key.kid
}
`, r.keyVaultKeyTemplate(data, `["encrypt", "decrypt"]`))
}

func (r AzapiDataPlaneActionTest) keyVaultKeySign(data acceptance.TestData) string {
	return fmt.Sprintf(`
%s

action "azapi_data_plane_action" "test" {
  config {
    type        = "Microsoft.KeyVault/vaults/keys@7.4"
    resource_id = trimprefix(azapi_data_plane_resource.key.output.key.kid, "https://")
    action      = "sign"
    body = {
      alg   = "RS256"
      value = replace(replace(trimsuffix(base64sha256("azapi signing acceptance test"), "="), "+", "-"), "/", "_")
    }
  }
}

resource "terraform_data" "signing" {
  input = azapi_data_plane_resource.key.output.key.kid

  lifecycle {
    action_trigger {
      events  = [after_create]
      actions = [action.azapi_data_plane_action.test]
    }
  }
}
`, r.keyVaultKeyTemplate(data, `["sign", "verify"]`))
}
