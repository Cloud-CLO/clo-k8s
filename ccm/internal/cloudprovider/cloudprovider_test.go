package cloudprovider

import (
	"strings"
	"testing"
)

func TestNewProvider_ValidConfig(t *testing.T) {
	config := `
apiToken: "test-token"
clusterID: "test-cluster"
projectID: "test-project"
`
	reader := strings.NewReader(config)
	provider, err := NewProvider(reader)
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}

	if provider == nil {
		t.Fatal("NewProvider returned nil")
	}

	if provider.ProviderName() != ProviderName {
		t.Errorf("Expected provider name %s, got %s", ProviderName, provider.ProviderName())
	}

	// Type assertion to access the underlying struct and check client type (this will fail compilation once we change the struct, acting as our "Red" test for struct change)
	// For now, we just want to ensure it works.
	// To strictly follow TDD "Red" phase for the *Refactor*, I should write a test that expects the *New* client type,
	// but I cannot write code that doesn't compile.
	// So the "Red" phase here is conceptual: The code currently uses the OLD client, so I will modify the code to use the NEW client.
	// The test ensures regression testing.
}
