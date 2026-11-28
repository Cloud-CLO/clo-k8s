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

func TestGetInstanceInternalAddressID(t *testing.T) {
	ctx := context.Background()
	mockClient := new(ClientWithResponsesInterface)
	cloud := &cloCloud{
		client:    mockClient,
		projectID: "test-project",
	}
	inst := &instancesV2{cloud: cloud}

	node := &v1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-node",
		},
		Spec: v1.NodeSpec{
			ProviderID: "clo://server-uuid",
		},
	}

	t.Run("success - finds internal address ID", func(t *testing.T) {
		// Mock Project Address List
		extAddr := "addr-uuid-external"
		intAddr := "addr-uuid-internal"
		serverEntity := "server"
		serverID := "server-uuid"

		resp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{
					{
						Id:       extAddr,
						External: true,
						AttachedTo: &cloapi.AttachedTo{
							Entity: serverEntity,
							Id:     serverID,
						},
					},
					{
						Id:       intAddr,
						External: false,
						AttachedTo: &cloapi.AttachedTo{
							Entity: serverEntity,
							Id:     serverID,
						},
					},
				},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}

		mockClient.On("ProjectAddressesListWithResponse", ctx, "test-project").Return(resp, nil).Once()

		addrID, err := inst.getInstanceInternalAddressID(ctx, node)

		assert.NoError(t, err)
		assert.Equal(t, "addr-uuid-internal", addrID)
		mockClient.AssertExpectations(t)
	})

	t.Run("failure - internal address not found", func(t *testing.T) {
		// Reset mocks if needed or use new one
		mockClient := new(ClientWithResponsesInterface)
		cloud := &cloCloud{
			client:    mockClient,
			projectID: "test-project",
		}
		inst := &instancesV2{cloud: cloud}

		// Mock only external address
		extAddr := "addr-uuid-external"
		serverEntity := "server"
		serverID := "server-uuid"

		resp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{
					{
						Id:       extAddr,
						External: true,
						AttachedTo: &cloapi.AttachedTo{
							Entity: serverEntity,
							Id:     serverID,
						},
					},
				},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, "test-project").Return(resp, nil).Once()

		addrID, err := inst.getInstanceInternalAddressID(ctx, node)

		assert.Error(t, err)
		assert.Contains(t, err.Error(), "no internal address found")
		assert.Empty(t, addrID)
		mockClient.AssertExpectations(t)
	})
}
