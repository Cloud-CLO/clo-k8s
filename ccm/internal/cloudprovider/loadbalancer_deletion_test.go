package cloudprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestEnsureLoadBalancerDeleted_MissingAnnotation(t *testing.T) {
	// 1. Setup mock server
	deleteCalled := false
	lbID := "lb-123"
	projectID := "test-project"
	clusterName := "test-cluster"
	serviceName := "test-service"
	namespace := "default"
	expectedLBName := clusterName + "-" + namespace + "-" + serviceName

	handler := http.NewServeMux()
	server := httptest.NewServer(handler)
	defer server.Close()

	// Mock List LoadBalancers (Search by name)
	handler.HandleFunc("/v2/projects/"+projectID+"/loadbalancers", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		resp := cloapi.ListLBDetailResponseSchema03553f75{
			Result: &[]cloapi.LBDetailResponseSchema{
				{
					Id:   lbID,
					Name: expectedLBName,
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	// Mock Delete LoadBalancer
	handler.HandleFunc("/v2/loadbalancers/"+lbID, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		deleteCalled = true
		w.WriteHeader(http.StatusOK)
	})

	// 2. Setup client pointing to mock server
	client, err := cloapi.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	mockAM := new(MockAddressManager)
	cloud := &cloCloud{
		projectID:      projectID,
		client:         client,
		kubeClient:     fake.NewSimpleClientset(),
		addressManager: mockAM,
	}
	lbService := &loadBalancerService{
		cloud:          cloud,
		addressManager: mockAM,
	}

	// 3. Test Data - Service WITHOUT Annotation
	service := &v1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      serviceName,
			Namespace: namespace,
			// No annotations
		},
	}

	// 4. Call EnsureLoadBalancerDeleted
	err = lbService.EnsureLoadBalancerDeleted(context.Background(), clusterName, service)
	if err != nil {
		t.Fatalf("EnsureLoadBalancerDeleted returned unexpected error: %v", err)
	}

	// 5. Assert that DELETE was called
	if !deleteCalled {
		t.Errorf("Expected LoadBalancer Delete to be called, but it wasn't. Logic failed to look up LB by name when annotation was missing.")
	}
}
