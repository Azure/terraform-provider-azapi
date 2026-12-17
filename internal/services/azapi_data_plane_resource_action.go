package services

import (
	"context"
	"fmt"
	"time"

	"github.com/Azure/terraform-provider-azapi/internal/clients"
	"github.com/Azure/terraform-provider-azapi/internal/docstrings"
	"github.com/Azure/terraform-provider-azapi/internal/services/common"
	"github.com/Azure/terraform-provider-azapi/internal/services/myvalidator"
	"github.com/Azure/terraform-provider-azapi/internal/services/parse"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/action"
	actionschema "github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	tffwdocs "github.com/magodo/terraform-plugin-framework-docs"
)

type AzapiDataPlaneResourceActionModel struct {
	Type       types.String  `tfsdk:"type"`
	ResourceId types.String  `tfsdk:"resource_id"`
	Action     types.String  `tfsdk:"action"`
	Method     types.String  `tfsdk:"method"`
	Body       types.Dynamic `tfsdk:"body"`
	Headers    types.Map     `tfsdk:"headers"`
}

type AzapiDataPlaneResourceAction struct {
	ProviderData *clients.Client
}

var _ action.Action = &AzapiDataPlaneResourceAction{}
var _ action.ActionWithConfigure = &AzapiDataPlaneResourceAction{}
var _ tffwdocs.ActionWithRenderOption = &AzapiDataPlaneResourceAction{}

func (a *AzapiDataPlaneResourceAction) Metadata(ctx context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = fmt.Sprintf("%s_data_plane_resource_action", req.ProviderTypeName)
}

func (a *AzapiDataPlaneResourceAction) Configure(ctx context.Context, req action.ConfigureRequest, resp *action.ConfigureResponse) {
	if v, ok := req.ProviderData.(*clients.Client); ok {
		a.ProviderData = v
	}
}

func (a *AzapiDataPlaneResourceAction) Schema(ctx context.Context, req action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = actionschema.Schema{
		MarkdownDescription: "Perform an action using Azure data plane API.",
		Attributes: map[string]actionschema.Attribute{
			"type": actionschema.StringAttribute{
				Required:            true,
				MarkdownDescription: docstrings.DataPlaneType(),
				Validators: []validator.String{
					myvalidator.StringIsResourceType(),
				},
			},
			"resource_id": actionschema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The ID of an existing data plane resource, including the service hostname and resource path, without the `https://` prefix. For example, `myvault.vault.azure.net/keys/mykey`.",
				Validators: []validator.String{
					myvalidator.StringIsNotEmpty(),
				},
			},
			"action": actionschema.StringAttribute{
				Optional:            true,
				MarkdownDescription: docstrings.ResourceAction(),
			},
			"method": actionschema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "HTTP method for the action. Defaults to POST.",
				Validators: []validator.String{
					stringvalidator.OneOf("POST", "PATCH", "PUT", "DELETE"),
				},
			},
			"body": actionschema.DynamicAttribute{
				Optional:            true,
				MarkdownDescription: docstrings.Body(),
				Validators: []validator.Dynamic{
					myvalidator.DynamicIsNotStringValidator(),
				},
			},
			"headers": actionschema.MapAttribute{
				Optional:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "Headers to include in the request. When a body is provided, the default `Content-Type` is `application/json`.",
			},
		},
	}
}

func (a *AzapiDataPlaneResourceAction) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config AzapiDataPlaneResourceActionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	method := config.Method.ValueString()
	if method == "" {
		method = "POST"
	}

	resourceID := config.ResourceId.ValueString()
	id, err := parse.DataPlaneResourceIDWithResourceType(resourceID, config.Type.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Invalid configuration", err.Error())
		return
	}
	if id.ID() == "" {
		resp.Diagnostics.AddError("Invalid configuration", fmt.Sprintf("Unsupported data plane resource type %q", config.Type.ValueString()))
		return
	}
	ctx = tflog.SetField(ctx, "resource_id", resourceID)

	var requestBody interface{}
	if err := unmarshalBody(config.Body, &requestBody); err != nil {
		resp.Diagnostics.AddError("Invalid request body", err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()

	if resp.SendProgress != nil {
		resp.SendProgress(action.InvokeProgressEvent{Message: "Invoking Azure data plane resource action"})
	}

	_, err = a.ProviderData.DataPlaneClient.Action(ctx, resourceID, config.Action.ValueString(), id.ApiVersion, method, requestBody, clients.RequestOptions{
		Headers: common.AsMapOfString(config.Headers),
	})
	if err != nil {
		resp.Diagnostics.AddError("Failed to perform action", fmt.Sprintf("performing action %s of %q: %+v", config.Action.ValueString(), resourceID, err))
		return
	}

	if resp.SendProgress != nil {
		resp.SendProgress(action.InvokeProgressEvent{Message: "Action completed"})
	}
}

func (a *AzapiDataPlaneResourceAction) RenderOption() tffwdocs.ActionRenderOption {
	return tffwdocs.ActionRenderOption{
		Examples: []tffwdocs.Example{
			{
				HCL: `
terraform {
  required_version = ">= 1.14.0"
  required_providers {
    azapi = {
      source = "Azure/azapi"
    }
  }
}

provider "azapi" {}

data "azapi_client_config" "current" {}

data "azapi_resource" "vault" {
  type                   = "Microsoft.KeyVault/vaults@2023-02-01"
  parent_id              = "${data.azapi_client_config.current.subscription_resource_id}/resourceGroups/example-resources"
  name                   = "example-vault"
  response_export_values = ["properties.vaultUri"]
}

resource "azapi_data_plane_resource" "key" {
  type      = "Microsoft.KeyVault/vaults/keys@7.4"
  parent_id = trimsuffix(trimprefix(data.azapi_resource.vault.output.properties.vaultUri, "https://"), "/")
  name      = "example-key"
  body = {
    kty      = "RSA"
    key_size = 2048
    key_ops  = ["encrypt", "decrypt"]
  }
}

action "azapi_data_plane_resource_action" "rotate_key" {
  config {
    type        = "Microsoft.KeyVault/vaults/keys@7.4"
    resource_id = azapi_data_plane_resource.key.id
    action      = "rotate"
  }
}

resource "terraform_data" "rotation" {
  # Change this value to trigger another key rotation.
  input = "1"

  lifecycle {
    action_trigger {
      events  = [after_create, after_update]
      actions = [action.azapi_data_plane_resource_action.rotate_key]
    }
  }
}`,
			},
			{
				HCL: `
action "azapi_data_plane_resource_action" "agent_details" {
  config {
    type        = "Microsoft.Foundry/agents@v1"
    resource_id = azapi_data_plane_resource.agent.id
    method      = "PATCH"
    headers = {
      Content-Type     = "application/merge-patch+json"
      Foundry-Features = "ExternalAgents=V1Preview,MicrosoftCopilot=V1Preview"
    }
    body = {
      agent_card = {
        version     = "1.0"
        description = "Example"
        skills      = []
      }
    }
  }
}`,
			},
		},
	}
}
