package identity_test

import (
	"testing"

	"github.com/Azure/terraform-provider-azapi/internal/azure"
	"github.com/Azure/terraform-provider-azapi/internal/azure/identity"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func Test_ExpandIdentity_typeInSchema(t *testing.T) {
	testcases := []struct {
		resourceType string
		apiVersion   string
		expected     string
	}{
		{
			resourceType: "Microsoft.Storage/storageAccounts",
			apiVersion:   "2025-08-01",
			expected:     "SystemAssigned,UserAssigned",
		},
		{
			resourceType: "Microsoft.Automation/automationAccounts",
			apiVersion:   "2023-11-01",
			expected:     "SystemAssigned, UserAssigned",
		},
		{
			resourceType: "Microsoft.Unknown/resources",
			apiVersion:   "2025-08-01",
			expected:     "SystemAssigned, UserAssigned",
		},
	}

	for _, tc := range testcases {
		t.Run(tc.resourceType, func(t *testing.T) {
			resourceDef, _ := azure.GetResourceDefinition(tc.resourceType, tc.apiVersion)
			out, err := identity.ExpandIdentity(identity.Model{
				Type: types.StringValue("SystemAssigned, UserAssigned"),
				IdentityIDs: types.ListValueMust(types.StringType, []attr.Value{
					types.StringValue("/subscriptions/00000000-0000-0000-0000-000000000000/resourceGroups/example/providers/Microsoft.ManagedIdentity/userAssignedIdentities/example"),
				}),
			}, resourceDef)
			if err != nil {
				t.Fatal(err)
			}
			if actual := out.(map[string]interface{})["type"]; actual != tc.expected {
				t.Fatalf("expected %q, got %q", tc.expected, actual)
			}
		})
	}
}
