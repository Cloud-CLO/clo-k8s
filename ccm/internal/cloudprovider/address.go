package cloudprovider

import (
	"context"
	"errors"
	"fmt"
	"time"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"k8s.io/klog/v2"
)

var (
	ErrAddressCreating = errors.New("address is being created")
	ErrNoFreeAddress   = errors.New("no free external address found")
)

// AddressManager defines the operations for managing CLO external IP addresses.
type AddressManager interface {
	// FindFreeAddress searches for an available external IP address in the project.
	FindFreeAddress(ctx context.Context, projectID string) (*cloapi.AddressSchema, error)

	// EnsureAddress returns a ready-to-use external IP address UUID.
	// If no free address exists, it initiates creation and returns ErrAddressCreating.
	EnsureAddress(ctx context.Context, projectID string) (string, error)

	// GetAddress returns the details of a specific address by its UUID.
	GetAddress(ctx context.Context, addressID string) (*cloapi.AddressSchema, error)

	// ListAddresses returns all addresses in the project.
	ListAddresses(ctx context.Context, projectID string) ([]cloapi.AddressSchema, error)

	// EnsureAddressForNode ensures a node has an external IP address.
	EnsureAddressForNode(ctx context.Context, serverID, projectID string) (string, error)

	// ReleaseAddressFromNode detaches and deletes an external IP address from a node.
	ReleaseAddressFromNode(ctx context.Context, serverID, projectID string) error
}

type addressManager struct {
	client cloapi.ClientWithResponsesInterface
}

func NewAddressManager(client cloapi.ClientWithResponsesInterface) AddressManager {
	return &addressManager{
		client: client,
	}
}

func (a *addressManager) FindFreeAddress(ctx context.Context, projectID string) (*cloapi.AddressSchema, error) {
	addresses, err := a.ListAddresses(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("failed to list addresses: %w", err)
	}

	for _, addr := range addresses {
		if addr.External && addr.AttachedTo == nil {
			return &addr, nil
		}
	}

	return nil, ErrNoFreeAddress
}

func (a *addressManager) ListAddresses(ctx context.Context, projectID string) ([]cloapi.AddressSchema, error) {
	resp, err := a.client.ProjectAddressesListWithResponse(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("failed to list addresses: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("failed to list addresses: %s (%s)", resp.Error.Message, resp.Error.Description)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, fmt.Errorf("failed to list addresses, status: %d", resp.StatusCode())
	}
	return *resp.OK.Result, nil
}

func (a *addressManager) EnsureAddress(ctx context.Context, projectID string) (string, error) {
	// 1. Try to find existing free address
	addr, err := a.FindFreeAddress(ctx, projectID)
	if err == nil {
		return addr.Id, nil
	}
	if !errors.Is(err, ErrNoFreeAddress) {
		return "", err
	}

	// 2. Create new address
	body := cloapi.AddressCreateJSONBody{}
	resp, err := a.client.AddressCreateWithResponse(ctx, projectID, cloapi.AddressCreateJSONRequestBody(body))
	if err != nil {
		return "", fmt.Errorf("failed to create address: %w", err)
	}
	if resp.Error != nil {
		return "", fmt.Errorf("failed to create address: %s (%s)", resp.Error.Message, resp.Error.Description)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return "", fmt.Errorf("failed to create address, status: %d", resp.StatusCode())
	}

	// 3. Return "Creating" error to force retry
	return "", ErrAddressCreating
}

func (a *addressManager) GetAddress(ctx context.Context, addressID string) (*cloapi.AddressSchema, error) {
	resp, err := a.client.AddressDetailWithResponse(ctx, addressID)
	if err != nil {
		return nil, fmt.Errorf("failed to get address details: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("failed to get address details: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, fmt.Errorf("failed to get address details, status: %d", resp.StatusCode())
	}

	return resp.OK.Result, nil
}

func (a *addressManager) EnsureAddressForNode(ctx context.Context, serverID, projectID string) (string, error) {
	addresses, err := a.ListAddresses(ctx, projectID)
	if err != nil {
		return "", err
	}

	// 1. Check if server already has an external address
	for _, addr := range addresses {
		if addr.External && addr.AttachedTo != nil && addr.AttachedTo.Entity == "server" && addr.AttachedTo.Id == serverID {
			return addr.Id, nil
		}
	}

	// 2. Find or create a free address
	addrID, err := a.EnsureAddress(ctx, projectID)
	if err != nil {
		return "", err
	}

	// 3. Attach it to the node
	body := cloapi.AddressAttachJSONBody{
		Entity: "server",
		Id:     serverID,
	}
	resp, err := a.client.AddressAttachWithResponse(ctx, addrID, cloapi.AddressAttachJSONRequestBody(body))
	if err != nil {
		return "", fmt.Errorf("failed to attach address %s to server %s: %w", addrID, serverID, err)
	}
	if resp.Error != nil {
		return "", fmt.Errorf("failed to attach address %s to server %s: %s", addrID, serverID, resp.Error.Message)
	}

	return addrID, nil
}

func (a *addressManager) ReleaseAddressFromNode(ctx context.Context, serverID, projectID string) error {
	addresses, err := a.ListAddresses(ctx, projectID)
	if err != nil {
		return err
	}

	for _, addr := range addresses {
		if addr.External && addr.AttachedTo != nil && addr.AttachedTo.Entity == "server" && addr.AttachedTo.Id == serverID {
			// 1. Detach
			detachResp, err := a.client.AddressDetachWithResponse(ctx, addr.Id)
			if err != nil {
				return fmt.Errorf("failed to detach address %s from server %s: %w", addr.Id, serverID, err)
			}
			if detachResp.Error != nil {
				return fmt.Errorf("failed to detach address %s from server %s: %s", addr.Id, serverID, detachResp.Error.Message)
			}

			// 2. Delete only if older than 7 days
			if time.Since(addr.CreatedIn) > 7*24*time.Hour {
				deleteResp, err := a.client.AddressDeleteWithResponse(ctx, addr.Id)
				if err != nil {
					return fmt.Errorf("failed to delete address %s: %w", addr.Id, err)
				}
				if deleteResp.Error != nil {
					return fmt.Errorf("failed to delete address %s: %s", addr.Id, deleteResp.Error.Message)
				}
			} else {
				klog.Infof("Address %s is younger than 7 days (created: %s), detaching but not deleting", addr.Id, addr.CreatedIn.Format(time.RFC3339))
			}
			return nil
		}
	}

	return nil
}
