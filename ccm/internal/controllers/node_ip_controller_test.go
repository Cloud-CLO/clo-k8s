package controllers

import (
	"context"
	"testing"

	cloudprovider "clo-k8s/ccm/internal/cloudprovider"
	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestNodeIPController_ReconcileNode(t *testing.T) {
	ctx := context.Background()
	projectID := "test-project"

	t.Run("node has annotation - ensure address and finalizer", func(t *testing.T) {
		mockAM := new(cloudprovider.MockAddressManager)

		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "node-1",
				Annotations: map[string]string{
					"clo.ru/external-ip": "true",
				},
			},
			Spec: v1.NodeSpec{
				ProviderID: "clo://server-1",
			},
		}
		client := fake.NewSimpleClientset(node)

		mockAM.On("EnsureAddressForNode", mock.Anything, "server-1", projectID).Return("addr-1", nil)
		extIP := "1.2.3.4"
		mockAM.On("GetAddress", mock.Anything, "addr-1").Return(&cloapi.AddressSchema{
			Id:      "addr-1",
			Address: &extIP,
		}, nil)

		c := &NodeIPController{
			client:         client,
			addressManager: mockAM,
			projectID:      projectID,
		}

		err := c.reconcileNode(ctx, node)

		if err != nil {
			t.Errorf("Unexpected error: %v", err)
		}

		// Verify finalizer and status ExternalIP were added via Patch
		actions := client.Actions()
		patchAction := findPatchAction(actions, "node-1")
		if patchAction == nil {
			t.Errorf("Expected patch action for node-1")
		}
		updatedNode, err := client.CoreV1().Nodes().Get(ctx, "node-1", metav1.GetOptions{})
		assert.NoError(t, err)
		assert.Contains(t, updatedNode.Status.Addresses, v1.NodeAddress{
			Type:    v1.NodeExternalIP,
			Address: extIP,
		})

		mockAM.AssertExpectations(t)
	})

	t.Run("node being deleted - release address and remove finalizer", func(t *testing.T) {
		mockAM := new(cloudprovider.MockAddressManager)

		now := metav1.Now()
		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name:              "node-1",
				DeletionTimestamp: &now,
				Finalizers:        []string{"clo.ru/external-ip-cleanup"},
			},
			Spec: v1.NodeSpec{
				ProviderID: "clo://server-1",
			},
		}
		client := fake.NewSimpleClientset(node)

		mockAM.On("ReleaseAddressFromNode", mock.Anything, "server-1", projectID).Return(nil)

		c := &NodeIPController{
			client:         client,
			addressManager: mockAM,
			projectID:      projectID,
		}

		err := c.reconcileNode(ctx, node)

		if err != nil {
			t.Errorf("Unexpected error: %v", err)
		}

		// Verify finalizer removal via Patch
		actions := client.Actions()
		patchAction := findPatchAction(actions, "node-1")
		if patchAction == nil {
			t.Errorf("Expected patch action for node-1")
		}

		mockAM.AssertExpectations(t)
	})

	t.Run("node annotation removed - release address and remove finalizer", func(t *testing.T) {
		mockAM := new(cloudprovider.MockAddressManager)

		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "node-1",
				Finalizers: []string{"clo.ru/external-ip-cleanup"},
			},
			Spec: v1.NodeSpec{
				ProviderID: "clo://server-1",
			},
			Status: v1.NodeStatus{
				Addresses: []v1.NodeAddress{
					{
						Type:    v1.NodeExternalIP,
						Address: "1.2.3.4",
					},
				},
			},
		}
		client := fake.NewSimpleClientset(node)

		mockAM.On("ReleaseAddressFromNode", mock.Anything, "server-1", projectID).Return(nil)

		c := &NodeIPController{
			client:         client,
			addressManager: mockAM,
			projectID:      projectID,
		}

		err := c.reconcileNode(ctx, node)

		if err != nil {
			t.Errorf("Unexpected error: %v", err)
		}

		// Verify finalizer removal via Patch
		actions := client.Actions()
		patchAction := findPatchAction(actions, "node-1")
		if patchAction == nil {
			t.Errorf("Expected patch action for node-1")
		}

		mockAM.AssertExpectations(t)
	})

	t.Run("worker node with external IP but without annotation - enforce release", func(t *testing.T) {
		mockAM := new(cloudprovider.MockAddressManager)

		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "worker-node-1",
			},
			Spec: v1.NodeSpec{
				ProviderID: "clo://worker-1",
			},
			Status: v1.NodeStatus{
				Addresses: []v1.NodeAddress{
					{
						Type:    v1.NodeExternalIP,
						Address: "1.1.1.1",
					},
				},
			},
		}
		client := fake.NewSimpleClientset(node)

		mockAM.On("ReleaseAddressFromNode", mock.Anything, "worker-1", projectID).Return(nil)

		c := &NodeIPController{
			client:         client,
			addressManager: mockAM,
			projectID:      projectID,
		}

		err := c.reconcileNode(ctx, node)

		assert.NoError(t, err)
		mockAM.AssertExpectations(t)
	})

	t.Run("control-plane node with external IP - skip release", func(t *testing.T) {
		mockAM := new(cloudprovider.MockAddressManager)

		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "cp-node",
				Labels: map[string]string{
					"node-role.kubernetes.io/control-plane": "",
				},
			},
			Spec: v1.NodeSpec{
				ProviderID: "clo://cp-1",
			},
			Status: v1.NodeStatus{
				Addresses: []v1.NodeAddress{
					{
						Type:    v1.NodeExternalIP,
						Address: "1.1.1.1",
					},
				},
			},
		}
		client := fake.NewSimpleClientset(node)

		c := &NodeIPController{
			client:         client,
			addressManager: mockAM,
			projectID:      projectID,
		}

		err := c.reconcileNode(ctx, node)

		assert.NoError(t, err)
		mockAM.AssertNotCalled(t, "ReleaseAddressFromNode", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("master node with external IP - skip release", func(t *testing.T) {
		mockAM := new(cloudprovider.MockAddressManager)

		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "master-node",
				Labels: map[string]string{
					"node-role.kubernetes.io/master": "",
				},
			},
			Spec: v1.NodeSpec{
				ProviderID: "clo://master-1",
			},
			Status: v1.NodeStatus{
				Addresses: []v1.NodeAddress{
					{
						Type:    v1.NodeExternalIP,
						Address: "1.1.1.1",
					},
				},
			},
		}
		client := fake.NewSimpleClientset(node)

		c := &NodeIPController{
			client:         client,
			addressManager: mockAM,
			projectID:      projectID,
		}

		err := c.reconcileNode(ctx, node)

		assert.NoError(t, err)
		mockAM.AssertNotCalled(t, "ReleaseAddressFromNode", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("node without clo providerID - skip", func(t *testing.T) {
		mockAM := new(cloudprovider.MockAddressManager)
		client := fake.NewSimpleClientset()

		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "other-node",
			},
			Spec: v1.NodeSpec{
				ProviderID: "aws://something",
			},
		}

		c := &NodeIPController{
			client:         client,
			addressManager: mockAM,
			projectID:      projectID,
		}

		err := c.reconcileNode(ctx, node)

		assert.NoError(t, err)
		mockAM.AssertNotCalled(t, "EnsureAddressForNode", mock.Anything, mock.Anything, mock.Anything)
	})

	t.Run("Name method", func(t *testing.T) {
		c := &NodeIPController{}
		assert.Equal(t, "clo-node-ip-controller", c.Name())
	})
}

func findPatchAction(actions []k8stesting.Action, name string) k8stesting.PatchAction {
	for _, action := range actions {
		if patchAction, ok := action.(k8stesting.PatchAction); ok {
			if patchAction.GetName() == name {
				return patchAction
			}
		}
	}
	return nil
}
