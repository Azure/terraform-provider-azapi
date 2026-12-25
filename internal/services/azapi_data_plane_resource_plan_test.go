package services_test

import (
	"context"
	"testing"

	"github.com/Azure/terraform-provider-azapi/internal/services"
	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestDataPlaneResourceModifyPlanReplaceTriggersRefs(t *testing.T) {
	testcases := []struct {
		name          string
		stateBody     types.Dynamic
		expectReplace bool
	}{
		{name: "null body after an import", stateBody: types.DynamicNull(), expectReplace: false},
		{name: "unchanged value", stateBody: stringBody("value", "s3cr3t"), expectReplace: false},
		{name: "changed value", stateBody: stringBody("value", "old"), expectReplace: true},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			r := &services.DataPlaneResource{}
			resourceSchema := dataPlaneResourceSchema(t, r)

			planModel := dataPlaneSecretModel(stringBody("value", "s3cr3t"))
			planModel.ReplaceTriggersRefs = types.ListValueMust(types.StringType, []attr.Value{types.StringValue("value")})
			stateModel := planModel
			stateModel.Body = tc.stateBody
			plan := dataPlanePlan(t, resourceSchema, planModel)
			state := tfsdk.State{Schema: resourceSchema, Raw: dataPlanePlan(t, resourceSchema, stateModel).Raw}

			request := resource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: resourceSchema, Raw: plan.Raw},
				Plan:   plan,
				State:  state,
			}
			setEmptyPrivateState(&request)
			response := resource.ModifyPlanResponse{Plan: plan}
			r.ModifyPlan(ctx, request, &response)
			if response.Diagnostics.HasError() {
				t.Fatalf("modifying plan: %+v", response.Diagnostics)
			}
			if replace := len(response.RequiresReplace) != 0; replace != tc.expectReplace {
				t.Fatalf("expected replace to be %t, got %t", tc.expectReplace, replace)
			}
		})
	}
}

func dataPlaneResourceSchema(t *testing.T, r *services.DataPlaneResource) schema.Schema {
	t.Helper()

	var response resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("building data plane resource schema: %+v", response.Diagnostics)
	}
	return response.Schema
}

func dataPlanePlan(t *testing.T, resourceSchema schema.Schema, model services.DataPlaneResourceModel) tfsdk.Plan {
	t.Helper()

	plan := tfsdk.Plan{Schema: resourceSchema}
	if diags := plan.Set(context.Background(), &model); diags.HasError() {
		t.Fatalf("setting data plane resource model: %+v", diags)
	}
	return plan
}

func dataPlaneSecretModel(body types.Dynamic) services.DataPlaneResourceModel {
	queryParameters := types.MapNull(types.ListType{ElemType: types.StringType})
	return services.DataPlaneResourceModel{
		ID:                    types.StringValue("example.vault.azure.net/secrets/test"),
		Name:                  types.StringValue("test"),
		ParentID:              types.StringValue("example.vault.azure.net"),
		Type:                  types.StringValue("Microsoft.KeyVault/vaults/secrets@7.4"),
		Body:                  body,
		SensitiveBodyVersion:  types.MapNull(types.StringType),
		IgnoreCasing:          types.BoolValue(false),
		IgnoreMissingProperty: types.BoolValue(true),
		ReplaceTriggersRefs:   types.ListNull(types.StringType),
		Retry:                 testRetryValue([]string{"NeverMatches"}),
		Locks:                 types.ListNull(types.StringType),
		CreateHeaders:         types.MapNull(types.StringType),
		CreateQueryParameters: queryParameters,
		UpdateHeaders:         types.MapNull(types.StringType),
		UpdateQueryParameters: queryParameters,
		DeleteHeaders:         types.MapNull(types.StringType),
		DeleteQueryParameters: queryParameters,
		ReadHeaders:           types.MapNull(types.StringType),
		ReadQueryParameters:   queryParameters,
		Timeouts: timeouts.Value{
			Object: types.ObjectNull(map[string]attr.Type{
				"create": types.StringType,
				"update": types.StringType,
				"read":   types.StringType,
				"delete": types.StringType,
			}),
		},
	}
}

func stringBody(key, value string) types.Dynamic {
	return types.DynamicValue(types.ObjectValueMust(
		map[string]attr.Type{key: types.StringType},
		map[string]attr.Value{key: types.StringValue(value)},
	))
}
