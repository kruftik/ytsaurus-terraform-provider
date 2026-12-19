package provider

import (
	"context"
	"testing"

	frameworkfunction "github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/provider"
)

func TestProviderRegistersFunctions(t *testing.T) {
	providerWithFunctions, ok := New().(provider.ProviderWithFunctions)
	if !ok {
		t.Fatal("provider must implement ProviderWithFunctions")
	}

	functions := providerWithFunctions.Functions(context.Background())
	got := make(map[string]bool, len(functions))
	for _, newFunction := range functions {
		var resp frameworkfunction.MetadataResponse
		newFunction().Metadata(context.Background(), frameworkfunction.MetadataRequest{}, &resp)
		got[resp.Name] = true
	}

	for _, name := range []string{"ysonencode_pretty", "ysonencode_text", "ysondecode"} {
		if !got[name] {
			t.Fatalf("expected provider to register function %q, got %v", name, got)
		}
	}
}
