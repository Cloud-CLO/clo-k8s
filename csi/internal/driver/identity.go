package driver

import (
	lib "clo-k8s/csi/pkg/csi"
	"context"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
)

type IdentityServer struct {
	lib.UnimplementedIdentityServer
	CLOapi *cloapi.ClientWithResponses
	Config *CloudConfig
}

// GetPluginInfo returns the driver name used as the StorageClass provisioner.
func (s *IdentityServer) GetPluginInfo(ctx context.Context, req *lib.GetPluginInfoRequest) (*lib.GetPluginInfoResponse, error) {
	return &lib.GetPluginInfoResponse{
		Name:          "com.clo.csi.driver",
		VendorVersion: "1.0.0",
	}, nil
}

// GetPluginCapabilities advertises that the driver supports the Controller service (creating/deleting cloud volumes).
func (s *IdentityServer) GetPluginCapabilities(ctx context.Context, req *lib.GetPluginCapabilitiesRequest) (*lib.GetPluginCapabilitiesResponse, error) {
	return &lib.GetPluginCapabilitiesResponse{
		Capabilities: []*lib.PluginCapability{
			{
				Type: &lib.PluginCapability_Service_{
					Service: &lib.PluginCapability_Service{
						Type: lib.PluginCapability_Service_CONTROLLER_SERVICE,
					},
				},
			},
		},
	}, nil
}

// Probe handles liveness checks; an empty response indicates the driver is healthy.
func (s *IdentityServer) Probe(ctx context.Context, req *lib.ProbeRequest) (*lib.ProbeResponse, error) {
	return &lib.ProbeResponse{}, nil
}
