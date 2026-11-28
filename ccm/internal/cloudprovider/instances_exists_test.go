package cloudprovider

import (
	"context"
	"net/http"
	"testing"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"github.com/stretchr/testify/assert"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestInstanceExists_ForeignProviderID(t *testing.T) {
	ctx := context.Background()
	mockClient := new(ClientWithResponsesInterface)
	cloud := &cloCloud{
		client:      mockClient,
		existsCache: make(map[string]existsCacheEntry),
	}
	inst := &instancesV2{cloud: cloud}

	t.Run("returns true for onprem:// provider ID without calling API", func(t *testing.T) {
		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "onprem-node",
			},
			Spec: v1.NodeSpec{
				ProviderID: "onprem://server-1",
			},
		}

		exists, err := inst.InstanceExists(ctx, node)

		assert.NoError(t, err)
		assert.True(t, exists)
		// mockClient expectations are empty, so if it's called, it will fail
		mockClient.AssertExpectations(t)
	})

	t.Run("returns true for aws:// provider ID without calling API", func(t *testing.T) {
		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "aws-node",
			},
			Spec: v1.NodeSpec{
				ProviderID: "aws://i-1234567890abcdef0",
			},
		}

		exists, err := inst.InstanceExists(ctx, node)

		assert.NoError(t, err)
		assert.True(t, exists)
		mockClient.AssertExpectations(t)
	})

	t.Run("returns true for node without uninitialized taint", func(t *testing.T) {
		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "vanilla-node",
			},
			Spec: v1.NodeSpec{
				// No provider ID
			},
			// No taints
		}

		exists, err := inst.InstanceExists(ctx, node)

		assert.NoError(t, err)
		assert.True(t, exists)
		mockClient.AssertExpectations(t)
	})

	t.Run("proceeds to API for node with uninitialized taint and no provider ID", func(t *testing.T) {
		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "new-clo-node",
			},
			Spec: v1.NodeSpec{
				Taints: []v1.Taint{
					{
						Key:    "node.cloudprovider.kubernetes.io/uninitialized",
						Effect: v1.TaintEffectNoSchedule,
					},
				},
			},
		}

		// It should call API (getServerIDFromNode -> getServerUUIDByName -> ProjectServerList)
		mockClient.On("ProjectServerListWithResponse", ctx, "").Return(&cloapi.ProjectServerListResponse{
			HTTPResponse: &http.Response{StatusCode: 404},
		}, &cloapi.ApiError{Code: http.StatusNotFound, Message: "not found"}).Once()

		exists, err := inst.InstanceExists(ctx, node)

		assert.Error(t, err)
		assert.False(t, exists)
		mockClient.AssertExpectations(t)
	})

	t.Run("returns false without error when ServerDetail returns 404", func(t *testing.T) {
		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "deleted-clo-node",
			},
			Spec: v1.NodeSpec{
				ProviderID: "clo://missing-server-uuid",
			},
		}

		mockClient.On("ServerDetailWithResponse", ctx, "missing-server-uuid").Return(&cloapi.ServerDetailResponse{
			HTTPResponse: &http.Response{StatusCode: 404},
		}, &cloapi.ApiError{Code: http.StatusNotFound, Message: "not found"}).Once()

		exists, err := inst.InstanceExists(ctx, node)

		assert.NoError(t, err)
		assert.False(t, exists)
		mockClient.AssertExpectations(t)
	})
}
