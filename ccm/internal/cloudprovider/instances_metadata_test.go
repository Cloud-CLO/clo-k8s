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

func TestInstanceMetadata(t *testing.T) {
	ctx := context.Background()

	t.Run("success - region populated correctly", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		cloud := &cloCloud{
			client:        mockClient,
			projectID:     "test-project",
			metadataCache: make(map[string]metadataCacheEntry),
		}
		inst := &instancesV2{cloud: cloud}

		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "test-node-1",
			},
			Spec: v1.NodeSpec{
				ProviderID: "clo://server-uuid-1",
			},
		}
		serverID := "server-uuid-1"
		datacenter := "Msk 1"

		serverResp := &cloapi.ServerDetailResponse{
			OK: &cloapi.ServerDetailSchema{
				Result: &cloapi.ServerSchema{
					Id:         serverID,
					Name:       "test-server",
					Status:     "ACTIVE",
					Datacenter: datacenter,
					Flavor: &cloapi.ServerFlavorSchema{
						Vcpus: 2,
						Ram:   4096,
					},
				},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}

		addrResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}

		mockClient.On("ServerDetailWithResponse", ctx, serverID).Return(serverResp, nil).Once()
		mockClient.On("ProjectAddressesListWithResponse", ctx, "test-project").Return(addrResp, nil).Once()

		meta, err := inst.InstanceMetadata(ctx, node)

		assert.NoError(t, err)
		assert.Equal(t, "msk1", meta.Region)
		mockClient.AssertExpectations(t)
	})

	t.Run("failure - empty datacenter", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		cloud := &cloCloud{
			client:        mockClient,
			projectID:     "test-project",
			metadataCache: make(map[string]metadataCacheEntry),
		}
		inst := &instancesV2{cloud: cloud}

		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "test-node-2",
			},
			Spec: v1.NodeSpec{
				ProviderID: "clo://server-uuid-2",
			},
		}
		serverID := "server-uuid-2"
		datacenter := ""

		serverResp := &cloapi.ServerDetailResponse{
			OK: &cloapi.ServerDetailSchema{
				Result: &cloapi.ServerSchema{
					Id:         serverID,
					Name:       "test-server",
					Status:     "ACTIVE",
					Datacenter: datacenter,
					Flavor: &cloapi.ServerFlavorSchema{
						Vcpus: 2,
						Ram:   4096,
					},
				},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}

		mockClient.On("ServerDetailWithResponse", ctx, serverID).Return(serverResp, nil).Once()

		meta, err := inst.InstanceMetadata(ctx, node)

		assert.Error(t, err)
		if err != nil {
			assert.Contains(t, err.Error(), "server datacenter is empty")
		}
		assert.Nil(t, meta)
		mockClient.AssertExpectations(t)
	})
}
