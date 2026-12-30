package clients

import (
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/arm"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
)

func TestDataPlaneClientCachedPipelineDomainBoundary(t *testing.T) {
	const testService cloud.ServiceName = "appConfig"
	client, err := NewDataPlaneClient(nil, &arm.ClientOptions{
		ClientOptions: arm.ClientOptions{}.ClientOptions,
	})
	if err != nil {
		t.Fatalf("NewDataPlaneClient failed: %v", err)
	}
	client.clientOptions.Cloud = cloud.Configuration{
		Services: map[cloud.ServiceName]cloud.ServiceConfiguration{
			cloud.ResourceManager: {
				Audience: "https://management.azure.com",
				Endpoint: "https://management.azure.com",
			},
			testService: {
				Audience: "https://azconfig.io",
				Endpoint: "https://azconfig.io",
			},
		},
	}

	if _, err := client.cachedPipeline("https://my-azconfig.io/kv/foo"); err != nil {
		t.Fatalf("cachedPipeline failed: %v", err)
	}
	if _, matched := client.cachedPipelines[string(testService)]; matched {
		t.Fatalf("lookalike host my-azconfig.io must not match azconfig.io service")
	}

	if _, err := client.cachedPipeline("https://store.azconfig.io:443/kv/foo"); err != nil {
		t.Fatalf("cachedPipeline failed for subdomain: %v", err)
	}
	if _, matched := client.cachedPipelines[string(testService)]; !matched {
		t.Fatalf("valid subdomain store.azconfig.io:443 should match azconfig.io service")
	}
}
