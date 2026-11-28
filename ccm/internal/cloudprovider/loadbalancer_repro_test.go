package cloudprovider

import (
	"context"
	"net/http"
	"testing"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"github.com/stretchr/testify/mock"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestEnsureLoadBalancer_Reproduction_InfiniteLoop(t *testing.T) {
	// Setup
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
			Name:      "repro-service",
			Namespace: "default",
			// NO ANNOTATION - simulating state where annotation is lost or not yet set
		},
		Spec: v1.ServiceSpec{
			Ports: []v1.ServicePort{
				{Port: 80, NodePort: 30080},
			},
		},
	}
	nodes := []*v1.Node{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "node-1"},
			Spec:       v1.NodeSpec{ProviderID: "clo://server-1-uuid"},
		},
	}

	// Helper mocks for address resolution (needed for EnsureLoadBalancer to proceed)
	mockAM.On("EnsureAddress", mock.Anything, "test-project").Return("addr-lb-uuid", nil)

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

	// --- CRITICAL TEST SETUP ---

	// 1. Simulate that the Load Balancer ALREADY EXISTS in the cloud (by name)
	expectedName := lbService.GetLoadBalancerName(context.Background(), clusterName, service)
	existingLBID := "existing-lb-id"

	// Mock List to return this existing LB
	// Note: The fix will rely on this. The current buggy code ignores it.
	listResp := &cloapi.LoadBalancerListResponse{
		OK: &cloapi.ListLBDetailResponseSchema03553f75{
			Result: &[]cloapi.LBDetailResponseSchema{
				{
					Id:        existingLBID,
					Name:      expectedName,
					Addresses: []string{"1.2.3.4"},
				},
			},
		},
		HTTPResponse: &http.Response{StatusCode: 200},
	}
	// We allow this call (optional for now, mandatory for fix)
	mockClient.On("LoadBalancerListWithResponse", mock.Anything, "test-project", mock.Anything).Return(listResp, nil).Maybe()

	// 2. We EXPECT that LoadBalancerCreate is NOT called.
	// If it IS called, the test should fail (this simulates the bug fix requirement).
	// However, to demonstrate the "Red" phase (proving the bug exists), we might want to confirm it IS called.
	// But standard TDD: Write the test that asserts the CORRECT behavior.
	// Correct behavior: NO Create call.
	// Current behavior: Create call.
	// Result: Failure.

	// To make the failure explicit and readable:
	// We will NOT mock LoadBalancerCreate. If it is called, the mock controller will report "Unexpected method call".

	// 3. We expect GetDetail to be called if the LB is found (to return status)
	detailResp := &cloapi.LoadBalancerDetailResponse{
		OK: &cloapi.DetailedLBDetailResponseSchema3be93d3a{
			Result: &cloapi.LBDetailResponseSchema{
				Id:        existingLBID,
				Addresses: []string{"addr-lb-uuid"},
			},
		},
		HTTPResponse: &http.Response{StatusCode: 200},
	}
	// This will be called if the fix works (it finds the ID and gets details)
	mockClient.On("LoadBalancerDetailWithResponse", mock.Anything, existingLBID).Return(detailResp, nil).Maybe()

	// Mock ListAddresses for status via AddressManager
	mockAM.On("ListAddresses", mock.Anything, "test-project").Return([]cloapi.AddressSchema{
		{
			Id:      "addr-lb-uuid",
			Address: func() *string { s := "1.2.3.4"; return &s }(),
		},
	}, nil).Maybe()

	// Also expect Rule List/Update if it finds it (EnsureLoadBalancer -> UpdateLoadBalancer)
	ruleListResp := &cloapi.RuleListResponse{
		OK: &cloapi.ListRuleDetailResponseSchema3c5257ad{
			Result: &[]cloapi.RuleDetailResponseSchema{
				{
					Id:                   "existing-rule-id",
					Address:              "addr-node-1-internal-uuid",
					ExternalProtocolPort: 80,
					InternalProtocolPort: 30080,
				},
			},
		},
		HTTPResponse: &http.Response{StatusCode: 200},
	}
	mockClient.On("RuleListWithResponse", mock.Anything, existingLBID).Return(ruleListResp, nil).Maybe()

	// --- EXECUTE ---
	status, err := lbService.EnsureLoadBalancer(context.Background(), clusterName, service, nodes)

	// --- ASSERTIONS ---
	if err != nil {
		// If it failed because of unexpected call to Create, that's what we want to see in the logs.
		t.Logf("EnsureLoadBalancer returned error: %v", err)
	}

	// Verify that Create was NOT called.
	// The mock object will automatically fail the test if an unexpected call happened.
	// But since we didn't mock Create, any call to it is unexpected.

	// However, to be absolutely sure we're failing for the right reason (calling Create),
	// we can check if the status returned matches the EXISTING lb.

	if status == nil {
		t.Log("Status is nil, likely due to failure")
	} else {
		if len(status.Ingress) == 0 || status.Ingress[0].IP != "1.2.3.4" {
			t.Errorf("Expected IP 1.2.3.4, got %v", status.Ingress)
		}
	}

	mockClient.AssertNotCalled(t, "LoadBalancerCreateWithResponse")
}
