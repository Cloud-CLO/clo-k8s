package cloudprovider

import (
	"context"
	"net/http"
	"testing"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestIgnoreForeignNodes(t *testing.T) {
	ctx := context.Background()
	mockClient := new(ClientWithResponsesInterface)
	cloud := &cloCloud{
		projectID: "test-project",
		client:    mockClient,
	}
	inst := &instancesV2{cloud: cloud}
	lbService := &loadBalancerService{
		cloud: cloud,
	}

	foreignNode := &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "foreign-node",
		},
		Spec: v1.NodeSpec{
			ProviderID: "aws:///i-1234567890abcdef0",
		},
	}

	cloNode := &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "clo-node",
		},
		Spec: v1.NodeSpec{
			ProviderID: "clo://server-clo-uuid",
		},
	}

	t.Run("InstanceExists returns true for foreign node", func(t *testing.T) {
		exists, err := inst.InstanceExists(ctx, foreignNode)
		assert.NoError(t, err)
		assert.True(t, exists)
	})

	t.Run("InstanceShutdown returns false for foreign node", func(t *testing.T) {
		shutdown, err := inst.InstanceShutdown(ctx, foreignNode)
		assert.NoError(t, err)
		assert.False(t, shutdown)
	})

	t.Run("InstanceMetadata returns error for foreign node", func(t *testing.T) {
		meta, err := inst.InstanceMetadata(ctx, foreignNode)
		assert.Error(t, err)
		assert.Nil(t, meta)
	})

	t.Run("ResolveNodeAddressIDs filters out foreign nodes", func(t *testing.T) {
		nodes := []*v1.Node{cloNode, foreignNode}

		// Mock Server List (only for CLO node)
		serverResp := &cloapi.ProjectServerListResponse{
			OK: &cloapi.PagServersSchema{
				Result: &[]cloapi.ServerSchema{
					{
						Id:        "server-clo-uuid",
						Name:      "clo-node",
						Addresses: &[]string{"addr-clo-uuid"},
					},
				},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectServerListWithResponse", mock.Anything, "test-project").Return(serverResp, nil)

		// Mock Address List
		addrResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{
					{
						Id:       "addr-clo-uuid",
						External: false,
						AttachedTo: &cloapi.AttachedTo{
							Entity: "server",
							Id:     "server-clo-uuid",
						},
					},
				},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", mock.Anything, "test-project").Return(addrResp, nil)

		ids, err := lbService.resolveNodeAddressIDs(ctx, nodes)

		assert.NoError(t, err)
		assert.Len(t, ids, 1)
		assert.Equal(t, "addr-clo-uuid", ids[0])
		mockClient.AssertExpectations(t)
	})
}
