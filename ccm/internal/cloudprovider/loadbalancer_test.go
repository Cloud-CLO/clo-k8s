package cloudprovider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"github.com/stretchr/testify/mock"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestUpdateLoadBalancer(t *testing.T) {
	// 1. Setup mock server
	handler := http.NewServeMux()
	server := httptest.NewServer(handler)
	defer server.Close()

	// 2. Setup client pointing to mock server
	client, err := cloapi.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	mockAM := new(MockAddressManager)
	cloud := &cloCloud{
		projectID:      "test-project",
		client:         client,
		kubeClient:     fake.NewSimpleClientset(),
		addressManager: mockAM,
	}
	lbService := &loadBalancerService{
		cloud:          cloud,
		addressManager: mockAM,
	}

	// 3. Test Data
	clusterName := "test-cluster"
	service := &v1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-service",
			Namespace: "default",
			Annotations: map[string]string{
				annotationLoadBalancerID: "lb-123",
			},
		},
		Spec: v1.ServiceSpec{
			Ports: []v1.ServicePort{
				{
					Port:     80,
					NodePort: 30080,
				},
			},
		},
	}
	nodes := []*v1.Node{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
			Status: v1.NodeStatus{
				Addresses: []v1.NodeAddress{
					{Type: v1.NodeInternalIP, Address: "10.0.0.1"},
				},
			},
		},
	}

	// 4. Scenarios

	// Scenario A: Add Rule
	// LB exists, has NO rules. We want 1 rule (for port 80).
	// Expect: GetLB (to check existence), ListRules (to diff), CreateRule.

	// Mock: List Rules and Create Rule
	ruleCreated := false
	handler.HandleFunc("/v2/loadbalancers/lb-123/rules", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case "GET":
			resp := cloapi.ListRuleDetailResponseSchema3c5257ad{
				Result: &[]cloapi.RuleDetailResponseSchema{},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		case "POST":
			ruleCreated = true
			w.WriteHeader(http.StatusOK)
			resp := cloapi.DetailedIdResponseSchema1c2cf2e4{
				Result: &cloapi.IdResponseSchema{Id: "rule-123"},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
	})

	// Mock: Server List (for name lookup)
	handler.HandleFunc("/v2/projects/test-project/servers", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := cloapi.PagServersSchema{
			Result: &[]cloapi.ServerSchema{
				{Id: "node-1-uuid", Name: "node-1", Addresses: &[]string{"node-1-addr-uuid"}},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	// Mock: Address List
	handler.HandleFunc("/v2/projects/test-project/addresses", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := cloapi.PagAddressSchema{
			Result: &[]cloapi.AddressSchema{
				{
					Id:       "node-1-addr-uuid",
					External: false,
					AttachedTo: &cloapi.AttachedTo{
						Entity: "server",
						Id:     "node-1-uuid",
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	})

	// Run Update
	// Note: Current implementation does NOTHING. So it won't call CreateRule.
	// This test is expected to FAIL (or pass trivially if I assert nothing happened, but I want to assert Action).

	mockAM.On("EnsureAddress", mock.Anything, "test-project").Return("addr-123", nil)

	err = lbService.UpdateLoadBalancer(context.Background(), clusterName, service, nodes)
	if err != nil {
		t.Errorf("UpdateLoadBalancer failed: %v", err)
	}

	// Assertion: Rule should have been created.
	// Since current impl is empty, ruleCreated will be false.
	if !ruleCreated {
		t.Errorf("Expected rule to be created, but it wasn't")
	}
}

func TestEnsureLoadBalancer_Create(t *testing.T) {
	mockClient := new(ClientWithResponsesInterface)
	mockAM := new(MockAddressManager)

	cloud := &cloCloud{
		projectID:      "test-project",
		client:         mockClient,
		kubeClient:     fake.NewSimpleClientset(),
		addressManager: mockAM,
	}
	lbService := &loadBalancerService{
		cloud:          cloud,
		addressManager: mockAM,
	}

	clusterName := "test-cluster"
	service := &v1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "new-service",
			Namespace: "default",
		},
		Spec: v1.ServiceSpec{
			Ports: []v1.ServicePort{
				{Port: 80, NodePort: 30080},
			},
		},
	}

	// Mock List to return empty (so Create is still called)
	listResp := &cloapi.LoadBalancerListResponse{
		OK: &cloapi.ListLBDetailResponseSchema03553f75{
			Result: &[]cloapi.LBDetailResponseSchema{},
		},
		HTTPResponse: &http.Response{StatusCode: 200},
	}
	mockClient.On("LoadBalancerListWithResponse", mock.Anything, "test-project", mock.Anything).Return(listResp, nil)

	// 1. Ensure Address (LB Address)
	mockAM.On("EnsureAddress", mock.Anything, "test-project").Return("addr-lb-uuid", nil)

	// 2. Mock Node Address IDs
	serviceNode := &v1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
		Spec:       v1.NodeSpec{ProviderID: "clo://server-1-uuid"},
	}
	nodes := []*v1.Node{serviceNode}

	// Mock Project Server List
	serverResp := &cloapi.ProjectServerListResponse{
		OK: &cloapi.PagServersSchema{
			Result: &[]cloapi.ServerSchema{
				{
					Id:        "server-1-uuid",
					Name:      "node-1",
					Addresses: &[]string{"addr-node-1-internal-uuid"},
				},
			},
		},
		HTTPResponse: &http.Response{StatusCode: 200},
	}
	mockClient.On("ProjectServerListWithResponse", mock.Anything, "test-project").Return(serverResp, nil)

	// Mock Project Address List
	addrResp := &cloapi.ProjectAddressesListResponse{
		OK: &cloapi.PagAddressSchema{
			Result: &[]cloapi.AddressSchema{
				{
					Id:       "addr-node-1-internal-uuid",
					External: false,
					AttachedTo: &cloapi.AttachedTo{
						Entity: "server",
						Id:     "server-1-uuid",
					},
				},
			},
		},
		HTTPResponse: &http.Response{StatusCode: 200},
	}
	mockClient.On("ProjectAddressesListWithResponse", mock.Anything, "test-project").Return(addrResp, nil)

	// 2. Create LB
	createResp := &cloapi.LoadBalancerCreateResponse{
		OK: &cloapi.DetailedIdResponseSchema0474e9ab{
			Result: &cloapi.IdResponseSchema{Id: "lb-new-id"},
		},
		HTTPResponse: &http.Response{StatusCode: 201},
	}

	mockClient.On("LoadBalancerCreateWithResponse",
		mock.Anything,
		"test-project",
		mock.MatchedBy(func(body cloapi.LoadBalancerCreateJSONRequestBody) bool {
			if body.Address == nil || *body.Address.Id != "addr-lb-uuid" {
				return false
			}
			// Check rules: should have addr-node-1-internal-uuid
			if body.Rules == nil || len(*body.Rules) == 0 {
				return false
			}
			return (*body.Rules)[0].AddressId == "addr-node-1-internal-uuid"
		}),
	).Return(createResp, nil)

	// 3. Get LB Details (called after creation)
	detailResp := &cloapi.LoadBalancerDetailResponse{
		OK: &cloapi.DetailedLBDetailResponseSchema3be93d3a{
			Result: &cloapi.LBDetailResponseSchema{
				Id:        "lb-new-id",
				Addresses: []string{"addr-lb-uuid"},
			},
		},
		HTTPResponse: &http.Response{StatusCode: 200},
	}
	mockClient.On("LoadBalancerDetailWithResponse", mock.Anything, "lb-new-id").Return(detailResp, nil)

	// Mock ListAddresses for status via AddressManager
	mockAM.On("ListAddresses", mock.Anything, "test-project").Return([]cloapi.AddressSchema{
		{
			Id:      "addr-lb-uuid",
			Address: func() *string { s := "1.2.3.4"; return &s }(),
		},
	}, nil)

	// Call
	status, err := lbService.EnsureLoadBalancer(context.Background(), clusterName, service, nodes)

	if err != nil {
		t.Fatalf("EnsureLoadBalancer failed: %v", err)
	}
	if status == nil {
		t.Fatal("Expected status, got nil")
	}

	mockClient.AssertExpectations(t)
	mockAM.AssertExpectations(t)
}

func TestSetLoadBalancerIDAnnotation(t *testing.T) {
	service := &v1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-service",
			Namespace: "default",
		},
	}
	kubeClient := fake.NewClientset(service.DeepCopy())
	lbService := &loadBalancerService{
		cloud: &cloCloud{
			kubeClient: kubeClient,
		},
	}

	lbService.setLoadBalancerIDAnnotation(context.Background(), service, "lb-uuid-123")

	if got := service.Annotations[annotationLoadBalancerID]; got != "lb-uuid-123" {
		t.Fatalf("expected in-memory annotation lb-uuid-123, got %q", got)
	}

	persisted, err := kubeClient.CoreV1().Services("default").Get(context.Background(), "test-service", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("failed to get persisted service: %v", err)
	}
	if got := persisted.Annotations[annotationLoadBalancerID]; got != "lb-uuid-123" {
		t.Fatalf("expected persisted annotation lb-uuid-123, got %q", got)
	}
}
