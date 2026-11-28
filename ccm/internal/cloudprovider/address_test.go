package cloudprovider

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func TestFindFreeAddress(t *testing.T) {
	ctx := context.Background()
	projectID := "test-project"

	t.Run("found free external address", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		addr1 := cloapi.AddressSchema{
			Id:       "addr-1",
			External: true,
			AttachedTo: &cloapi.AttachedTo{
				Entity: "server",
				Id:     "server-1",
			},
		}
		addr2 := cloapi.AddressSchema{
			Id:         "addr-2",
			External:   true,
			AttachedTo: nil,
		}

		resp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{addr1, addr2},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}

		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(resp, nil)

		freeAddr, err := am.FindFreeAddress(ctx, projectID)

		assert.NoError(t, err)
		assert.NotNil(t, freeAddr)
		assert.Equal(t, "addr-2", freeAddr.Id)
		mockClient.AssertExpectations(t)
	})

	t.Run("no free addresses", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		resp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}

		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(resp, nil)

		freeAddr, err := am.FindFreeAddress(ctx, projectID)

		assert.ErrorIs(t, err, ErrNoFreeAddress)
		assert.Nil(t, freeAddr)
		mockClient.AssertExpectations(t)
	})
}

func TestEnsureAddress(t *testing.T) {
	ctx := context.Background()
	projectID := "test-project"

	t.Run("existing free address", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		addr := cloapi.AddressSchema{
			Id:         "addr-exist",
			External:   true,
			AttachedTo: nil,
		}

		resp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{addr},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}

		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(resp, nil)

		id, err := am.EnsureAddress(ctx, projectID)

		assert.NoError(t, err)
		assert.Equal(t, "addr-exist", id)
		mockClient.AssertExpectations(t)
	})

	t.Run("create new address", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		listResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(listResp, nil)

		// 2. Create called
		createResp := &cloapi.AddressCreateResponse{
			OK: &cloapi.AddressCreateSchema{
				Result: &cloapi.IdResponseSchema{Id: "addr-new"},
			},
			HTTPResponse: &http.Response{StatusCode: 201},
		}
		// Expect Create call
		mockClient.On("AddressCreateWithResponse", ctx, projectID, mock.Anything, mock.Anything).Return(createResp, nil)

		id, err := am.EnsureAddress(ctx, projectID)

		assert.ErrorIs(t, err, ErrAddressCreating)
		assert.Equal(t, "", id)
		mockClient.AssertExpectations(t)
	})

	t.Run("create failure", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		listResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(listResp, nil)

		mockClient.On("AddressCreateWithResponse", ctx, projectID, mock.Anything, mock.Anything).Return(nil, errors.New("api error"))

		id, err := am.EnsureAddress(ctx, projectID)

		assert.Error(t, err)
		assert.NotErrorIs(t, err, ErrAddressCreating)
		assert.Equal(t, "", id)
		mockClient.AssertExpectations(t)
	})
}

func TestEnsureAddressForNode(t *testing.T) {
	ctx := context.Background()
	projectID := "test-project"
	serverID := "test-server"

	t.Run("already has external address", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		addr := cloapi.AddressSchema{
			Id:       "addr-attached",
			External: true,
			AttachedTo: &cloapi.AttachedTo{
				Entity: "server",
				Id:     serverID,
			},
		}

		resp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{addr},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(resp, nil)

		id, err := am.EnsureAddressForNode(ctx, serverID, projectID)

		assert.NoError(t, err)
		assert.Equal(t, "addr-attached", id)
		mockClient.AssertExpectations(t)
	})

	t.Run("attach existing free address", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		// 1. List addresses - find free
		addrFree := cloapi.AddressSchema{
			Id:         "addr-free",
			External:   true,
			AttachedTo: nil,
		}
		listResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{addrFree},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(listResp, nil)

		// 2. Attach call
		attachResp := &cloapi.AddressAttachResponse{
			HTTPResponse: &http.Response{StatusCode: 204},
		}
		mockClient.On("AddressAttachWithResponse", ctx, "addr-free", mock.MatchedBy(func(body cloapi.AddressAttachJSONRequestBody) bool {
			return body.Entity == "server" && body.Id == serverID
		}), mock.Anything).Return(attachResp, nil)

		id, err := am.EnsureAddressForNode(ctx, serverID, projectID)

		assert.NoError(t, err)
		assert.Equal(t, "addr-free", id)
		mockClient.AssertExpectations(t)
	})

	t.Run("create and attach new address", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		// 1. List - none free
		listResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(listResp, nil)

		// 2. Create
		createResp := &cloapi.AddressCreateResponse{
			OK: &cloapi.AddressCreateSchema{
				Result: &cloapi.IdResponseSchema{Id: "addr-new"},
			},
			HTTPResponse: &http.Response{StatusCode: 201},
		}
		mockClient.On("AddressCreateWithResponse", ctx, projectID, mock.Anything, mock.Anything).Return(createResp, nil)

		id, err := am.EnsureAddressForNode(ctx, serverID, projectID)

		assert.ErrorIs(t, err, ErrAddressCreating)
		assert.Equal(t, "", id)
		mockClient.AssertExpectations(t)
	})
}

func TestReleaseAddressFromNode(t *testing.T) {
	ctx := context.Background()
	projectID := "test-project"
	serverID := "test-server"

	t.Run("detach and delete existing address", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		addr := cloapi.AddressSchema{
			Id:        "addr-to-release",
			External:  true,
			CreatedIn: time.Now().Add(-8 * 24 * time.Hour), // Older than 7 days
			AttachedTo: &cloapi.AttachedTo{
				Entity: "server",
				Id:     serverID,
			},
		}
		listResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{addr},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(listResp, nil)

		// 1. Detach
		detachResp := &cloapi.AddressDetachResponse{
			HTTPResponse: &http.Response{StatusCode: 204},
		}
		mockClient.On("AddressDetachWithResponse", ctx, "addr-to-release", mock.Anything).Return(detachResp, nil)

		// 2. Delete
		deleteResp := &cloapi.AddressDeleteResponse{
			HTTPResponse: &http.Response{StatusCode: 204},
		}
		mockClient.On("AddressDeleteWithResponse", ctx, "addr-to-release", mock.Anything).Return(deleteResp, nil)

		err := am.ReleaseAddressFromNode(ctx, serverID, projectID)

		assert.NoError(t, err)
		mockClient.AssertExpectations(t)
	})

	t.Run("detach but do not delete young address", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		// Create address that is only 1 day old
		addr := cloapi.AddressSchema{
			Id:        "addr-young",
			External:  true,
			CreatedIn: time.Now().Add(-24 * time.Hour),
			AttachedTo: &cloapi.AttachedTo{
				Entity: "server",
				Id:     serverID,
			},
		}
		listResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{addr},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(listResp, nil)

		// 1. Detach
		detachResp := &cloapi.AddressDetachResponse{
			HTTPResponse: &http.Response{StatusCode: 204},
		}
		mockClient.On("AddressDetachWithResponse", ctx, "addr-young", mock.Anything).Return(detachResp, nil)

		// 2. Delete should NOT be called

		err := am.ReleaseAddressFromNode(ctx, serverID, projectID)

		assert.NoError(t, err)
		mockClient.AssertExpectations(t)
	})

	t.Run("no address to release", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		listResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(listResp, nil)

		err := am.ReleaseAddressFromNode(ctx, serverID, projectID)

		assert.NoError(t, err)
		mockClient.AssertExpectations(t)
	})

	t.Run("detach error", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		addr := cloapi.AddressSchema{
			Id:       "addr-err",
			External: true,
			AttachedTo: &cloapi.AttachedTo{
				Entity: "server",
				Id:     serverID,
			},
		}
		listResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{addr},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(listResp, nil)

		mockClient.On("AddressDetachWithResponse", ctx, "addr-err", mock.Anything).Return(nil, errors.New("api error"))

		err := am.ReleaseAddressFromNode(ctx, serverID, projectID)

		assert.Error(t, err)
		mockClient.AssertExpectations(t)
	})

	t.Run("delete error", func(t *testing.T) {
		mockClient := new(ClientWithResponsesInterface)
		am := NewAddressManager(mockClient)

		addr := cloapi.AddressSchema{
			Id:        "addr-del-err",
			External:  true,
			CreatedIn: time.Now().Add(-8 * 24 * time.Hour),
			AttachedTo: &cloapi.AttachedTo{
				Entity: "server",
				Id:     serverID,
			},
		}
		listResp := &cloapi.ProjectAddressesListResponse{
			OK: &cloapi.PagAddressSchema{
				Result: &[]cloapi.AddressSchema{addr},
			},
			HTTPResponse: &http.Response{StatusCode: 200},
		}
		mockClient.On("ProjectAddressesListWithResponse", ctx, projectID, mock.Anything).Return(listResp, nil)

		detachResp := &cloapi.AddressDetachResponse{
			HTTPResponse: &http.Response{StatusCode: 204},
		}
		mockClient.On("AddressDetachWithResponse", ctx, "addr-del-err", mock.Anything).Return(detachResp, nil)

		mockClient.On("AddressDeleteWithResponse", ctx, "addr-del-err", mock.Anything).Return(nil, errors.New("delete error"))

		err := am.ReleaseAddressFromNode(ctx, serverID, projectID)

		assert.Error(t, err)
		mockClient.AssertExpectations(t)
	})
}
