package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/terraform-provider-azapi/internal/clients"
	"github.com/Azure/terraform-provider-azapi/internal/docstrings"
	"github.com/Azure/terraform-provider-azapi/internal/locks"
	"github.com/Azure/terraform-provider-azapi/internal/retry"
	"github.com/Azure/terraform-provider-azapi/internal/services/common"
	"github.com/Azure/terraform-provider-azapi/internal/services/defaults"
	"github.com/Azure/terraform-provider-azapi/internal/services/dynamic"
	"github.com/Azure/terraform-provider-azapi/internal/services/migration"
	"github.com/Azure/terraform-provider-azapi/internal/services/myplanmodifier"
	"github.com/Azure/terraform-provider-azapi/internal/services/myvalidator"
	"github.com/Azure/terraform-provider-azapi/internal/services/parse"
	"github.com/Azure/terraform-provider-azapi/internal/skip"
	"github.com/Azure/terraform-provider-azapi/utils"
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	tffwdocs "github.com/magodo/terraform-plugin-framework-docs"
)

type ActionResourceModel struct {
	ID                            types.String     `tfsdk:"id"`
	Type                          types.String     `tfsdk:"type"`
	ResourceId                    types.String     `tfsdk:"resource_id"`
	Action                        types.String     `tfsdk:"action"`
	Method                        types.String     `tfsdk:"method"`
	Body                          types.Dynamic    `tfsdk:"body"`
	SensitiveBody                 types.Dynamic    `tfsdk:"sensitive_body"`
	SensitiveBodyVersion          types.Map        `tfsdk:"sensitive_body_version"`
	When                          types.String     `tfsdk:"when"`
	Locks                         types.List       `tfsdk:"locks"`
	IgnoreNotFound                types.Bool       `tfsdk:"ignore_not_found"`
	Exist                         types.Bool       `tfsdk:"exist"`
	TolerateError                 types.Bool       `tfsdk:"tolerate_error"`
	Error                         types.Object     `tfsdk:"error"`
	ResponseExportValues          types.Dynamic    `tfsdk:"response_export_values"`
	SensitiveResponseExportValues types.Dynamic    `tfsdk:"sensitive_response_export_values"`
	Output                        types.Dynamic    `tfsdk:"output"`
	SensitiveOutput               types.Dynamic    `tfsdk:"sensitive_output"`
	Timeouts                      timeouts.Value   `tfsdk:"timeouts" skip_on:"update"`
	Retry                         retry.RetryValue `tfsdk:"retry" skip_on:"update"`
	Headers                       types.Map        `tfsdk:"headers"`
	QueryParameters               types.Map        `tfsdk:"query_parameters"`
}

type ActionResource struct {
	ProviderData *clients.Client
}

var actionErrorAttrTypes = map[string]attr.Type{
	"status_code": types.Int64Type,
	"body":        types.DynamicType,
}

var (
	_ resource.Resource                 = &ActionResource{}
	_ resource.ResourceWithConfigure    = &ActionResource{}
	_ resource.ResourceWithModifyPlan   = &ActionResource{}
	_ resource.ResourceWithUpgradeState = &ActionResource{}
	_ tffwdocs.ResourceWithRenderOption = &ActionResource{}
)

func (r *ActionResource) Configure(ctx context.Context, request resource.ConfigureRequest, response *resource.ConfigureResponse) {
	if v, ok := request.ProviderData.(*clients.Client); ok {
		r.ProviderData = v
	}
}

func (r *ActionResource) Metadata(ctx context.Context, request resource.MetadataRequest, response *resource.MetadataResponse) {
	response.TypeName = request.ProviderTypeName + "_resource_action"
}

func (r *ActionResource) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		0: migration.AzapiResourceActionMigrationV0ToV2(ctx),
		1: migration.AzapiResourceActionMigrationV1ToV2(ctx),
		2: migration.AzapiResourceActionMigrationV2ToV3(ctx),
	}
}

func (r *ActionResource) Schema(ctx context.Context, request resource.SchemaRequest, response *resource.SchemaResponse) {
	response.Schema = schema.Schema{
		MarkdownDescription: "This resource allows you to perform an action on an existing Azure resource. It is useful for performing actions that modify the state of an Azure resource without managing its lifecycle in Terraform, e.g., starting or stopping an Azure Virtual Machine. Please note that when deleting this resource, no action will be performed on the Azure resource unless the `when` argument is set to `destroy`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
				MarkdownDescription: docstrings.ID(),
			},

			"type": schema.StringAttribute{
				Required: true,
				Validators: []validator.String{
					myvalidator.StringIsResourceType(),
				},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplaceIf(func(ctx context.Context, request planmodifier.StringRequest, response *stringplanmodifier.RequiresReplaceIfFuncResponse) {
						if request.PlanValue.IsUnknown() {
							response.RequiresReplace = true
							return
						}

						aResourceType, _, err := utils.GetAzureResourceTypeApiVersion(request.PlanValue.ValueString())
						if err != nil {
							tflog.Warn(ctx, "unable to parse resource type for RequiresReplaceIf check", map[string]interface{}{
								"resource_type": request.PlanValue.ValueString(),
							})
							return
						}
						bResourceType, _, err := utils.GetAzureResourceTypeApiVersion(request.StateValue.ValueString())
						if err != nil {
							tflog.Warn(ctx, "unable to parse resource type for RequiresReplaceIf check", map[string]interface{}{
								"resource_type": request.StateValue.ValueString(),
							})
							return
						}

						response.RequiresReplace = !strings.EqualFold(aResourceType, bResourceType)
					}, "resource type changed", "resource type changed"),
				},
				MarkdownDescription: docstrings.Type(),
			},

			"resource_id": schema.StringAttribute{
				Required: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				Validators: []validator.String{
					myvalidator.StringIsResourceID(),
				},
				MarkdownDescription: "The ID of an existing Azure source.",
			},

			"action": schema.StringAttribute{
				Optional: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
				MarkdownDescription: docstrings.ResourceAction(),
			},

			"method": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Default:  defaults.StringDefault("POST"),
				Validators: []validator.String{
					stringvalidator.OneOf("POST", "PATCH", "PUT", "DELETE", "GET", "HEAD"),
				},
				MarkdownDescription: "Specifies the HTTP method of the azure resource action.",
			},

			// The body attribute is a dynamic attribute that only allows users to specify the resource body as an HCL object
			"body": schema.DynamicAttribute{
				Optional: true,
				PlanModifiers: []planmodifier.Dynamic{
					myplanmodifier.DynamicUseStateWhen(dynamic.SemanticallyEqual),
				},
				MarkdownDescription: docstrings.Body(),
				Validators: []validator.Dynamic{
					myvalidator.DynamicIsNotStringValidator(),
				},
			},

			"sensitive_body": schema.DynamicAttribute{
				Optional:            true,
				WriteOnly:           true,
				MarkdownDescription: docstrings.SensitiveBody(),
			},

			"sensitive_body_version": schema.MapAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				MarkdownDescription: docstrings.SensitiveBodyVersion(),
			},

			"when": schema.StringAttribute{
				Optional: true,
				Computed: true,
				Default:  defaults.StringDefault("apply"),
				Validators: []validator.String{
					stringvalidator.OneOf("apply", "destroy"),
				},
				MarkdownDescription: "When to perform the action.",
			},

			"locks": schema.ListAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Validators: []validator.List{
					listvalidator.ValueStringsAre(myvalidator.StringIsNotEmpty()),
				},
				MarkdownDescription: docstrings.Locks(),
			},

			"ignore_not_found": schema.BoolAttribute{
				Optional:            true,
				MarkdownDescription: "If set to `true`, the resource action will ignore `Not Found` errors returned from the Azure API. Default is `false`.",
			},

			"response_export_values": schema.DynamicAttribute{
				Optional: true,
				PlanModifiers: []planmodifier.Dynamic{
					myplanmodifier.DynamicUseStateWhen(dynamic.SemanticallyEqual),
				},
				MarkdownDescription: docstrings.ResponseExportValues(),
			},

			"sensitive_response_export_values": schema.DynamicAttribute{
				Optional: true,
				PlanModifiers: []planmodifier.Dynamic{
					myplanmodifier.DynamicUseStateWhen(dynamic.SemanticallyEqual),
				},
				MarkdownDescription: docstrings.ResponseExportValues(),
			},
			"exist": schema.BoolAttribute{
				Computed:            true,
				MarkdownDescription: "Indicates whether the resource action was successfully performed.",
			},

			"tolerate_error": schema.BoolAttribute{
				Optional:            true,
				Computed:            true,
				Default:             defaults.BoolDefault(false),
				MarkdownDescription: "Whether to tolerate API error response (i.e. non-2xx status code) of the `Create`/`Update` call. If set to `true` and the API returns a non-2xx status code, the error response will be stored in `error` instead of failing the action. This only applies to the main action request when `when` is `apply`, not polling or `Delete`.",
			},

			"error": schema.SingleNestedAttribute{
				Computed:            true,
				MarkdownDescription: "The error response of the action, which is only populated when `tolerate_error` is `true` and the API returns a non-2xx status code.",
				Attributes: map[string]schema.Attribute{
					"status_code": schema.Int64Attribute{
						Computed:            true,
						MarkdownDescription: "The HTTP status code of the error response.",
					},
					"body": schema.DynamicAttribute{
						Computed:            true,
						MarkdownDescription: "The body of the error response decoded as JSON.",
					},
				},
			},

			"output": schema.DynamicAttribute{
				Computed:            true,
				MarkdownDescription: docstrings.Output("azapi_resource_action"),
			},

			"sensitive_output": schema.DynamicAttribute{
				Computed:            true,
				Sensitive:           true,
				MarkdownDescription: docstrings.SensitiveOutput("azapi_resource_action"),
			},

			"retry": retry.RetrySchema(ctx),

			"headers": schema.MapAttribute{
				ElementType:         types.StringType,
				Optional:            true,
				MarkdownDescription: "A map of headers to include in the request.",
			},

			"query_parameters": schema.MapAttribute{
				ElementType: types.ListType{
					ElemType: types.StringType,
				},
				Optional:            true,
				MarkdownDescription: "A map of query parameters to include in the request.",
			},
		},

		Blocks: map[string]schema.Block{
			"timeouts": timeouts.Block(ctx, timeouts.Opts{
				Create: true,
				Update: true,
				Read:   true,
				Delete: true,
			}),
		},

		Version: 3,
	}
}

func (r *ActionResource) ModifyPlan(ctx context.Context, request resource.ModifyPlanRequest, response *resource.ModifyPlanResponse) {
	var config, plan, state *ActionResourceModel
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...)
	response.Diagnostics.Append(request.State.Get(ctx, &state)...)
	if response.Diagnostics.HasError() {
		return
	}

	// destroy doesn't need to modify plan
	if config == nil {
		return
	}

	if !config.SensitiveBody.IsNull() && config.When.ValueString() == "destroy" {
		response.Diagnostics.AddError(
			"Invalid configuration",
			`The argument "sensitive_body" is not supported when "when" is set to "destroy", because write-only configuration is not available during the destroy operation.`,
		)
		return
	}

	if plan.TolerateError.ValueBool() && plan.When.ValueString() == "destroy" {
		response.Diagnostics.AddError(
			"Invalid configuration",
			`The argument "tolerate_error" is not supported when "when" is set to "destroy".`,
		)
		return
	}

	actionWillRun := plan.When.IsUnknown() || plan.When.ValueString() == "apply"
	// Preserve state by default; set unknown only when an apply-time action is expected.
	if state != nil {
		plan.Exist = state.Exist
		plan.Error = state.Error
	}

	if state == nil || !dynamic.SemanticallyEqual(config.Body, state.Body) {
		plan.Output = basetypes.NewDynamicUnknown()
		plan.SensitiveOutput = basetypes.NewDynamicUnknown()
		if actionWillRun {
			plan.Exist = basetypes.NewBoolUnknown()
			plan.Error = types.ObjectUnknown(actionErrorAttrTypes)
		}
	} else {
		plan.Output = state.Output
		if !plan.ResponseExportValues.Equal(state.ResponseExportValues) {
			plan.Output = basetypes.NewDynamicUnknown()
		}
		plan.SensitiveOutput = state.SensitiveOutput
		if !plan.SensitiveResponseExportValues.Equal(state.SensitiveResponseExportValues) {
			plan.SensitiveOutput = basetypes.NewDynamicUnknown()
		}

		if actionWillRun && !skip.CanSkipExternalRequest(*state, *plan, "update") {
			// The action response can vary between runs, so output fields must remain unknown until apply.
			plan.Output = basetypes.NewDynamicUnknown()
			plan.SensitiveOutput = basetypes.NewDynamicUnknown()
			plan.Exist = basetypes.NewBoolUnknown()
			plan.Error = types.ObjectUnknown(actionErrorAttrTypes)
		}

		diff, diags := ephemeralBodyChangeInPlan(ctx, request.Private, config.SensitiveBody, config.SensitiveBodyVersion, state.SensitiveBodyVersion)
		if response.Diagnostics.Append(diags...); response.Diagnostics.HasError() {
			return
		}
		if diff {
			tflog.Info(ctx, `"sensitive_body" has changed`)
			plan.Output = basetypes.NewDynamicUnknown()
			plan.SensitiveOutput = basetypes.NewDynamicUnknown()
			if actionWillRun {
				plan.Exist = basetypes.NewBoolUnknown()
				plan.Error = types.ObjectUnknown(actionErrorAttrTypes)
			}
		}
	}

	// If tolerate_error is false (or unset), or action won't run on apply, error will always be null.
	if !actionWillRun || (!plan.TolerateError.IsUnknown() && !plan.TolerateError.ValueBool()) {
		plan.Error = types.ObjectNull(actionErrorAttrTypes)
	}

	response.Diagnostics.Append(response.Plan.Set(ctx, plan)...)
}

func (r *ActionResource) Create(ctx context.Context, request resource.CreateRequest, response *resource.CreateResponse) {
	var model, config ActionResourceModel
	if response.Diagnostics.Append(request.Plan.Get(ctx, &model)...); response.Diagnostics.HasError() {
		return
	}
	if response.Diagnostics.Append(request.Config.Get(ctx, &config)...); response.Diagnostics.HasError() {
		return
	}

	timeout, diags := model.Timeouts.Create(ctx, 30*time.Minute)
	if response.Diagnostics.Append(diags...); response.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if model.When.ValueString() == "apply" {
		r.Action(ctx, model, config, &response.State, &response.Diagnostics, response.Private, types.MapNull(types.StringType))
	} else {
		id, err := parse.ResourceIDWithResourceType(model.ResourceId.ValueString(), model.Type.ValueString())
		if err != nil {
			response.Diagnostics.AddError("Invalid configuration", err.Error())
			return
		}
		resourceId := id.ID()
		if actionName := model.Action.ValueString(); actionName != "" {
			resourceId = fmt.Sprintf("%s/%s", id.ID(), actionName)
		}
		model.ID = basetypes.NewStringValue(resourceId)
		model.Output = basetypes.NewDynamicNull()
		model.SensitiveOutput = basetypes.NewDynamicNull()
		model.Exist = basetypes.NewBoolNull()
		model.Error = types.ObjectNull(actionErrorAttrTypes)
		response.Diagnostics.Append(response.State.Set(ctx, model)...)
	}
}

func (r *ActionResource) Update(ctx context.Context, request resource.UpdateRequest, response *resource.UpdateResponse) {
	var state, plan, config ActionResourceModel
	if response.Diagnostics.Append(request.Plan.Get(ctx, &plan)...); response.Diagnostics.HasError() {
		return
	}
	if response.Diagnostics.Append(request.State.Get(ctx, &state)...); response.Diagnostics.HasError() {
		return
	}
	if response.Diagnostics.Append(request.Config.Get(ctx, &config)...); response.Diagnostics.HasError() {
		return
	}

	timeout, diags := plan.Timeouts.Update(ctx, 30*time.Minute)
	if response.Diagnostics.Append(diags...); response.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// See if we can skip the external API call (changes are to state only)
	if skip.CanSkipExternalRequest(state, plan, "update") {
		tflog.Debug(ctx, "azapi_resource.CreateUpdate skipping external request as no unskippable changes were detected")
		response.Diagnostics.Append(response.State.Set(ctx, plan)...)
		return
	}
	tflog.Debug(ctx, "azapi_resource.CreateUpdate proceeding with external request as no skippable changes were detected")

	if plan.When.ValueString() == "apply" {
		r.Action(ctx, plan, config, &response.State, &response.Diagnostics, response.Private, state.SensitiveBodyVersion)
	} else {
		response.Diagnostics.Append(response.State.Set(ctx, plan)...)
	}
}

func (r *ActionResource) Delete(ctx context.Context, request resource.DeleteRequest, response *resource.DeleteResponse) {
	var model ActionResourceModel
	if response.Diagnostics.Append(request.State.Get(ctx, &model)...); response.Diagnostics.HasError() {
		return
	}

	if model.When.ValueString() == "destroy" {
		r.Action(ctx, model, ActionResourceModel{}, &response.State, &response.Diagnostics, nil, types.MapNull(types.StringType))
	}
}

func (r *ActionResource) Read(ctx context.Context, request resource.ReadRequest, response *resource.ReadResponse) {
	var state ActionResourceModel
	if response.Diagnostics.Append(request.State.Get(ctx, &state)...); response.Diagnostics.HasError() {
		return
	}

	if state.When.IsNull() {
		state.When = basetypes.NewStringValue("apply")
	}
	if state.TolerateError.IsNull() {
		state.TolerateError = basetypes.NewBoolValue(false)
	}

	response.Diagnostics.Append(response.State.Set(ctx, state)...)
}

func (r *ActionResource) Action(ctx context.Context, model ActionResourceModel, config ActionResourceModel, state *tfsdk.State, diagnostics *diag.Diagnostics, privateData PrivateData, priorSensitiveBodyVersion types.Map) {
	actionTimeout, diags := model.Timeouts.Create(ctx, 30*time.Minute)
	diagnostics.Append(diags...)
	if diagnostics.HasError() {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, actionTimeout)
	defer cancel()

	id, err := parse.ResourceIDWithResourceType(model.ResourceId.ValueString(), model.Type.ValueString())
	if err != nil {
		diagnostics.AddError("Invalid configuration", err.Error())
		return
	}

	ctx = tflog.SetField(ctx, "resource_id", id.ID())

	requestBody, err := buildActionRequestBody(model.Body, config.SensitiveBody, model.SensitiveBodyVersion, priorSensitiveBodyVersion)
	if err != nil {
		diagnostics.AddError("Invalid request body", err.Error())
		return
	}

	lockIds := common.AsStringList(model.Locks)
	slices.Sort(lockIds)
	for _, lockId := range lockIds {
		locks.ByID(lockId)
		defer locks.UnlockByID(lockId)
	}

	requestOptions := clients.RequestOptions{
		Headers:         common.AsMapOfString(model.Headers),
		QueryParameters: clients.NewQueryParameters(common.AsMapOfLists(model.QueryParameters)),
	}
	requestOptions.RetryOptions, requestOptions.LastRetryError = clients.NewRetryOptions(model.Retry)

	resourceId := id.ID()
	if actionName := model.Action.ValueString(); actionName != "" {
		resourceId = fmt.Sprintf("%s/%s", id.ID(), actionName)
	}
	model.ID = basetypes.NewStringValue(resourceId)

	client := r.ProviderData.ResourceClient
	responseBody, err := client.Action(ctx, id.AzureResourceId, model.Action.ValueString(), id.ApiVersion, model.Method.ValueString(), requestBody, requestOptions)
	model.Exist = basetypes.NewBoolValue(true)
	model.Error = types.ObjectNull(actionErrorAttrTypes)
	if err != nil {
		var respErr *azcore.ResponseError
		var pollingErr *clients.PollingError
		switch {
		case utils.ResponseErrorWasNotFound(err) && model.IgnoreNotFound.ValueBool():
			model.Exist = basetypes.NewBoolValue(false)
			tflog.Info(ctx, fmt.Sprintf("The resource %q was not found, but the ignore_not_found option is set to true so the error is being ignored.", id.ID()))
		case model.When.ValueString() == "apply" && model.TolerateError.ValueBool() && !errors.As(err, &pollingErr) && errors.As(err, &respErr):
			errBody, decodeErr := decodeErrorBody(respErr.RawResponse)
			if decodeErr != nil {
				diagnostics.AddError("Failed to decode error body", decodeErr.Error())
				return
			}
			var diags diag.Diagnostics
			model.Error, diags = types.ObjectValue(actionErrorAttrTypes, map[string]attr.Value{
				"status_code": types.Int64Value(int64(respErr.StatusCode)),
				"body":        errBody,
			})
			diagnostics.Append(diags...)
			if diagnostics.HasError() {
				return
			}
			model.Exist = basetypes.NewBoolValue(false)
			model.Output = basetypes.NewDynamicNull()
			model.SensitiveOutput = basetypes.NewDynamicNull()

			diagnostics.Append(state.Set(ctx, model)...)
			if diagnostics.HasError() {
				return
			}
			setActionPrivateData(ctx, model, config, privateData, diagnostics)
			return
		default:
			diagnostics.AddError("Failed to perform action", fmt.Errorf("performing action %s of %q: %+v", model.Action.ValueString(), id, err).Error())
			return
		}
	}

	output, err := buildOutputFromBody(responseBody, model.ResponseExportValues, nil)
	if err != nil {
		diagnostics.AddError("Failed to build output", err.Error())
		return
	}
	model.Output = output

	sensitiveOutput, err := buildOutputFromBody(responseBody, model.SensitiveResponseExportValues, nil)
	if err != nil {
		diagnostics.AddError("Failed to build sensitive output", err.Error())
		return
	}
	model.SensitiveOutput = sensitiveOutput

	diagnostics.Append(state.Set(ctx, model)...)
	if diagnostics.HasError() {
		return
	}

	setActionPrivateData(ctx, model, config, privateData, diagnostics)
}

func setActionPrivateData(ctx context.Context, model ActionResourceModel, config ActionResourceModel, privateData PrivateData, diagnostics *diag.Diagnostics) {
	if privateData == nil {
		return
	}
	if model.SensitiveBodyVersion.IsNull() {
		writeOnlyBytes, err := dynamic.ToJSON(config.SensitiveBody)
		if err != nil {
			diagnostics.AddError("Invalid sensitive_body", err.Error())
			return
		}
		diagnostics.Append(ephemeralBodyPrivateMgr.Set(ctx, privateData, writeOnlyBytes)...)
	} else {
		diagnostics.Append(ephemeralBodyPrivateMgr.Set(ctx, privateData, nil)...)
	}
}

func decodeErrorBody(resp *http.Response) (types.Dynamic, error) {
	if resp == nil {
		return types.DynamicNull(), nil
	}
	payload, err := runtime.Payload(resp)
	if err != nil {
		return types.DynamicNull(), err
	}
	payload = bytes.TrimSpace(bytes.TrimPrefix(payload, []byte("\xef\xbb\xbf")))
	if len(payload) == 0 || string(payload) == "null" {
		return types.DynamicNull(), nil
	}
	errBody, err := dynamic.FromJSONImplied(payload)
	if err != nil {
		return types.DynamicNull(), err
	}
	return errBody, nil
}

func buildActionRequestBody(body types.Dynamic, sensitiveBody types.Dynamic, sensitiveBodyVersion types.Map, priorSensitiveBodyVersion types.Map) (interface{}, error) {
	var requestBody interface{}
	if err := unmarshalBody(body, &requestBody); err != nil {
		return nil, fmt.Errorf(`the argument "body" is invalid: %s`, err.Error())
	}

	if sensitiveBody.IsNull() {
		return requestBody, nil
	}

	writeOnlyBody, err := unmarshalSensitiveBody(sensitiveBody, sensitiveBodyVersion, priorSensitiveBodyVersion)
	if err != nil {
		return nil, fmt.Errorf(`the argument "sensitive_body" is invalid: %s`, err.Error())
	}
	if writeOnlyBody == nil {
		return requestBody, nil
	}
	if requestBody == nil {
		return writeOnlyBody, nil
	}
	return utils.MergeObject(requestBody, writeOnlyBody), nil
}

func (r *ActionResource) RenderOption() tffwdocs.ResourceRenderOption {
	return tffwdocs.ResourceRenderOption{
		Examples: []tffwdocs.Example{
			{
				HCL: `
terraform {
  required_providers {
    azapi = {
      source = "Azure/azapi"
    }
  }
}

provider "azapi" {
}

provider "azurerm" {
  features {}
}

variable "enabled" {
  type        = bool
  default     = false
  description = "whether start the spring service"
}

resource "azurerm_resource_group" "example" {
  name     = "example-rg"
  location = "west europe"
}

resource "azurerm_spring_cloud_service" "test" {
  name                = "example-spring"
  resource_group_name = azurerm_resource_group.test.name
  location            = azurerm_resource_group.test.location
  sku_name            = "S0"
}

resource "azapi_resource_action" "start" {
  type                   = "Microsoft.AppPlatform/Spring@2022-05-01-preview"
  resource_id            = azurerm_spring_cloud_service.test.id
  action                 = "start"
  response_export_values = ["*"]

  count = var.enabled ? 1 : 0
}

resource "azapi_resource_action" "stop" {
  type                   = "Microsoft.AppPlatform/Spring@2022-05-01-preview"
  resource_id            = azurerm_spring_cloud_service.test.id
  action                 = "stop"
  response_export_values = ["*"]

  count = var.enabled ? 0 : 1
}
`,
			},
		},
	}
}
