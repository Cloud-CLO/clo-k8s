package controllers

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes/fake"
	cloudprovider "k8s.io/cloud-provider"
)

// MockCloudProvider implementation
type MockCloudProvider struct {
	mock.Mock
}

func (m *MockCloudProvider) Initialize(clientBuilder cloudprovider.ControllerClientBuilder, stop <-chan struct{}) {
}
func (m *MockCloudProvider) LoadBalancer() (cloudprovider.LoadBalancer, bool) {
	return nil, false
}
func (m *MockCloudProvider) Instances() (cloudprovider.Instances, bool) {
	return nil, false
}
func (m *MockCloudProvider) Zones() (cloudprovider.Zones, bool) {
	return nil, false
}
func (m *MockCloudProvider) Clusters() (cloudprovider.Clusters, bool) {
	return nil, false
}
func (m *MockCloudProvider) Routes() (cloudprovider.Routes, bool) {
	return nil, false
}
func (m *MockCloudProvider) ProviderName() string {
	return "mock"
}
func (m *MockCloudProvider) HasClusterID() bool {
	return true
}
func (m *MockCloudProvider) InstancesV2() (cloudprovider.InstancesV2, bool) {
	args := m.Called()
	if args.Get(0) == nil {
		return nil, args.Bool(1)
	}
	return args.Get(0).(cloudprovider.InstancesV2), args.Bool(1)
}

// MockInstancesV2 implementation
type MockInstancesV2 struct {
	mock.Mock
}

func (m *MockInstancesV2) InstanceExists(ctx context.Context, node *v1.Node) (bool, error) {
	return true, nil
}
func (m *MockInstancesV2) InstanceShutdown(ctx context.Context, node *v1.Node) (bool, error) {
	return false, nil
}
func (m *MockInstancesV2) InstanceMetadata(ctx context.Context, node *v1.Node) (*cloudprovider.InstanceMetadata, error) {
	args := m.Called(ctx, node)
	if args.Get(0) == nil {
		return nil, args.Error(1)
	}
	return args.Get(0).(*cloudprovider.InstanceMetadata), args.Error(1)
}

func (m *MockInstancesV2) InitializeNode(ctx context.Context, node *v1.Node) error {
	args := m.Called(ctx, node)
	if args.Get(0) != nil {
		node.Labels["hosting.provider.com/type"] = "clo"
		node.Labels["hosting.provider.com/project"] = "test-project"
	}
	return args.Error(0)
}

func TestReconcileNode(t *testing.T) {
	ctx := context.Background()

	nodeName := "test-node"
	node := &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: nodeName,
			Labels: map[string]string{
				v1.LabelTopologyRegion: "old-region",
			},
		},
	}

	// Create fake client with initial node
	client := fake.NewSimpleClientset(node)
	informerFactory := informers.NewSharedInformerFactory(client, 0)

	mockCloud := new(MockCloudProvider)
	mockInstances := new(MockInstancesV2)

	// Setup expectations
	mockCloud.On("InstancesV2").Return(mockInstances, true)
	mockInstances.On("InstanceMetadata", ctx, mock.Anything).Return(&cloudprovider.InstanceMetadata{
		Region: "new-region",
	}, nil)
	mockInstances.On("InitializeNode", ctx, mock.Anything).Return(nil)

	reconciler := NewLabelReconciler(client, informerFactory, mockCloud, time.Hour)

	// Inject the node into the lister cache
	err := informerFactory.Core().V1().Nodes().Informer().GetStore().Add(node)
	assert.NoError(t, err)

	// Execute reconcile
	err = reconciler.reconcileNode(ctx, node)
	assert.NoError(t, err)

	// Check if update occurred
	updatedNode, err := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	assert.NoError(t, err)
	assert.Equal(t, "new-region", updatedNode.Labels[v1.LabelTopologyRegion])
	mockCloud.AssertExpectations(t)
	mockInstances.AssertExpectations(t)
}

func TestReconcileNode_WithCLOLabels(t *testing.T) {
	ctx := context.Background()

	nodeName := "test-node-labels"
	node := &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: nodeName,
			Labels: map[string]string{
				v1.LabelTopologyRegion: "msk1",
			},
		},
	}

	client := fake.NewSimpleClientset(node)
	informerFactory := informers.NewSharedInformerFactory(client, 0)

	mockCloud := new(MockCloudProvider)
	mockInstances := new(MockInstancesV2)

	mockCloud.On("InstancesV2").Return(mockInstances, true)
	mockInstances.On("InstanceMetadata", ctx, mock.Anything).Return(&cloudprovider.InstanceMetadata{
		Region: "msk1",
	}, nil)
	// Return non-nil to trigger adding labels in mock
	mockInstances.On("InitializeNode", ctx, mock.Anything).Return(nil).Run(func(args mock.Arguments) {
		n := args.Get(1).(*v1.Node)
		if n.Labels == nil {
			n.Labels = make(map[string]string)
		}
		n.Labels["hosting.provider.com/type"] = "clo"
		n.Labels["hosting.provider.com/project"] = "test-project"
	})

	reconciler := NewLabelReconciler(client, informerFactory, mockCloud, time.Hour)
	err := informerFactory.Core().V1().Nodes().Informer().GetStore().Add(node)
	assert.NoError(t, err)

	err = reconciler.reconcileNode(ctx, node)
	assert.NoError(t, err)

	updatedNode, err := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	assert.NoError(t, err)
	assert.Equal(t, "clo", updatedNode.Labels["hosting.provider.com/type"])
	assert.Equal(t, "test-project", updatedNode.Labels["hosting.provider.com/project"])
	assert.Equal(t, "msk1", updatedNode.Labels[v1.LabelTopologyRegion])
}

func TestReconcileNode_NoUpdateNeeded(t *testing.T) {
	ctx := context.Background()

	nodeName := "test-node-ok"
	node := &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: nodeName,
			Labels: map[string]string{
				v1.LabelTopologyRegion: "correct-region",
			},
		},
	}

	client := fake.NewSimpleClientset(node)
	informerFactory := informers.NewSharedInformerFactory(client, 0)

	mockCloud := new(MockCloudProvider)
	mockInstances := new(MockInstancesV2)

	mockCloud.On("InstancesV2").Return(mockInstances, true)
	mockInstances.On("InstanceMetadata", ctx, mock.Anything).Return(&cloudprovider.InstanceMetadata{
		Region: "correct-region",
	}, nil)
	mockInstances.On("InitializeNode", ctx, mock.Anything).Return(nil)

	reconciler := NewLabelReconciler(client, informerFactory, mockCloud, time.Hour)

	err := reconciler.reconcileNode(ctx, node)
	assert.NoError(t, err)

	// Ensure no actions were recorded on the client (except maybe list/watch from informer init? no, we check actions)
	// Actually fake client records actions. 'Patch' action should NOT be present.
	for _, action := range client.Actions() {
		if action.GetVerb() == "patch" {
			t.Errorf("Unexpected patch action: %v", action)
		}
	}
}
