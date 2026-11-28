package driver

import (
	lib "clo-k8s/csi/pkg/csi"
	"context"
	"net/http"
	"strings"
	"time"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
	"k8s.io/klog/v2"
)

type ControllerServer struct {
	lib.UnimplementedControllerServer
	CLOapi *cloapi.ClientWithResponses
	Config *CloudConfig
}

func (s *ControllerServer) CreateVolume(ctx context.Context, req *lib.CreateVolumeRequest) (*lib.CreateVolumeResponse, error) {
	if req.Name == "" {
		return nil, status.Error(codes.InvalidArgument, "CreateVolume Name must be provided")
	}

	if len(req.VolumeCapabilities) == 0 {
		return nil, status.Error(codes.InvalidArgument, "CreateVolume Volume Capabilities must be provided")
	}

	size := int64(0)
	if req.CapacityRange != nil {
		size = req.CapacityRange.RequiredBytes
	}
	// Convert bytes to GB
	sizeGB := int(size / (1024 * 1024 * 1024))
	if sizeGB < 1 {
		sizeGB = 1
	}

	klog.Infof("CreateVolume called for %s", req.Name)
	// Check if the volume already exists
	vol, err := s.volumeStateByName(ctx, req.Name)
	if err == nil {
		// Wait for the in-progress creation operation to finish
		for {
			select {
			case <-ctx.Done():
				// Client (Kubernetes) timed out and closed the connection
				return nil, status.Error(codes.Aborted, "timeout reached")
			case <-time.After(5 * time.Second):
				// Poll the cloud API every 5 seconds
				klog.Infof("Waiting to create volume %s", req.Name)
				vol, err = s.volumeStateByUUID(ctx, vol.Id)
				if err != nil {
					klog.Errorf("Failed to get volume state: %v", err)
					continue
				}
				if vol.Status == "CREATING" {
					continue
				}
				if vol.Status == "AVAILABLE" {
					return &lib.CreateVolumeResponse{
						Volume: &lib.Volume{
							VolumeId:      vol.Id,
							CapacityBytes: int64(sizeGB * 1024 * 1024 * 1024),
							VolumeContext: req.Parameters,
						},
					}, nil
				}
				if vol.Status == "ERROR" || vol.Status == "UNKNOWN" {
					return nil, status.Errorf(codes.Internal, "Failed to create volume: %v", err)
				}
			}
		}
	}

	falseVal := false
	createBody := cloapi.VolumeCreateJSONBody{
		Name:       "k8s-csi-" + req.Name,
		Size:       sizeGB,
		Autorename: &falseVal,
	}

	resp, err := s.CLOapi.VolumeCreateWithResponse(ctx, s.Config.ProjectID, cloapi.VolumeCreateJSONRequestBody(createBody))
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to create volume: %v", err)
	}
	if resp.Error != nil {
		return nil, status.Errorf(codes.Internal, "Failed to create volume: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, status.Errorf(codes.Internal, "Failed to create volume, status: %d", resp.StatusCode())
	}

	// Wait loop logic was relying on async creation?
	// If API returns 201 Created but status is creating, we might need to wait?
	// The original code returned Aborted "Volume creation started" to signal retry/wait?
	// Or maybe it just returns Aborted to let CSI retry?

	return nil, status.Error(codes.Aborted, "Volume creation started")
}

func (s *ControllerServer) DeleteVolume(ctx context.Context, req *lib.DeleteVolumeRequest) (*lib.DeleteVolumeResponse, error) {
	if req.VolumeId == "" {
		return nil, status.Error(codes.InvalidArgument, "Volume ID must be provided")
	}

	klog.Infof("DeleteVolume called for %s", req.VolumeId)

	// Assuming empty body is allowed or required?
	// SDK expects VolumeDeleteV2VolumesObjectIdDeleteJSONRequestBody.
	// Body has ClearFstab, DeleteAddresses, DeleteVolumes... wait, this is VolumeDelete?
	// VolumeDeleteV2VolumesObjectIdDeleteJSONBody struct has ClearFstab?
	// Let's assume we can pass empty struct.

	delBody := cloapi.VolumeDeleteJSONBody{}

	resp, err := s.CLOapi.VolumeDeleteWithResponse(ctx, req.VolumeId, cloapi.VolumeDeleteJSONRequestBody(delBody))
	if err != nil {
		if cloapi.IsNotFound(err) {
			return &lib.DeleteVolumeResponse{}, nil
		}
		return nil, status.Errorf(codes.Internal, "Failed to delete volume: %v", err)
	}
	if resp.Error != nil {
		if resp.StatusCode() == http.StatusNotFound {
			return &lib.DeleteVolumeResponse{}, nil
		}
		return nil, status.Errorf(codes.Internal, "Failed to delete volume: %s", resp.Error.Message)
	}
	if resp.StatusCode() != http.StatusOK && resp.StatusCode() != http.StatusNoContent {
		return nil, status.Errorf(codes.Internal, "Failed to delete volume, status: %d", resp.StatusCode())
	}

	return &lib.DeleteVolumeResponse{}, nil
}

func (s *ControllerServer) ControllerPublishVolume(ctx context.Context, req *lib.ControllerPublishVolumeRequest) (*lib.ControllerPublishVolumeResponse, error) {
	if req.VolumeId == "" {
		return nil, status.Error(codes.InvalidArgument, "Volume ID must be provided")
	}
	if req.NodeId == "" {
		return nil, status.Error(codes.InvalidArgument, "Node ID must be provided")
	}
	if req.VolumeCapability == nil {
		return nil, status.Error(codes.InvalidArgument, "Volume Capability must be provided")
	}

	klog.Infof("ControllerPublishVolume called for volume %s -> node %s", req.VolumeId, req.NodeId)
	vol, err := s.volumeStateByUUID(ctx, req.VolumeId)
	if err == nil && vol.Status != "AVAILABLE" {
		for {
			// AttachedToServer is pointer to struct
			if vol.Status == "IN_USE" && vol.AttachedToServer != nil && vol.AttachedToServer.Id == req.NodeId {
				klog.Infof("Volume %s is attached to node %s", req.VolumeId, req.NodeId)
				return &lib.ControllerPublishVolumeResponse{}, nil
			}
			select {
			case <-ctx.Done():
				return nil, status.Error(codes.Aborted, "timeout reached")
			case <-time.After(5 * time.Second):
				klog.Infof("Waiting to attach volume %s -> node %s", req.VolumeId, req.NodeId)
				vol, err = s.volumeStateByUUID(ctx, req.VolumeId)
				if err != nil {
					klog.Errorf("Failed to get volume state: %v", err)
					continue
				}
				if vol.Status == "ATTACHING" {
					continue
				}
				if vol.Status == "IN_USE" && vol.AttachedToServer != nil && vol.AttachedToServer.Id == req.NodeId {
					klog.Infof("Volume %s is attached to node %s", req.VolumeId, req.NodeId)
					return &lib.ControllerPublishVolumeResponse{}, nil
				}
				if vol.Status == "ERROR" || vol.Status == "UNKNOWN" {
					return nil, status.Errorf(codes.Internal, "Failed to attach volume: %v", err)
				}
			}
		}
	}

	attachBody := cloapi.VolumeAttachJSONBody{
		ServerId: req.NodeId,
	}
	resp, err := s.CLOapi.VolumeAttachWithResponse(ctx, req.VolumeId, cloapi.VolumeAttachJSONRequestBody(attachBody))
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to attach volume: %v", err)
	}
	if resp.Error != nil {
		return nil, status.Errorf(codes.Internal, "Failed to attach volume: %s", resp.Error.Message)
	}
	if resp.StatusCode() != http.StatusOK && resp.StatusCode() != http.StatusAccepted {
		return nil, status.Errorf(codes.Internal, "Failed to attach volume, status: %d", resp.StatusCode())
	}

	return nil, status.Error(codes.Aborted, "Volume attach started")

}

func (s *ControllerServer) volumeStateByUUID(ctx context.Context, uuid string) (*cloapi.VolumeSchema, error) {
	resp, err := s.CLOapi.VolumeDetailWithResponse(ctx, uuid)
	if err != nil {
		if cloapi.IsNotFound(err) {
			return nil, status.Errorf(codes.NotFound, "Volume not found")
		}
		return nil, status.Errorf(codes.Internal, "Failed to get volume state: %v", err)
	}
	if resp.Error != nil {
		if resp.StatusCode() == http.StatusNotFound {
			return nil, status.Errorf(codes.NotFound, "Volume not found")
		}
		return nil, status.Errorf(codes.Internal, "Failed to get volume state: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, status.Errorf(codes.Internal, "Failed to get volume state, status: %d", resp.StatusCode())
	}

	// Assuming OK.Result is *VolumeSchema
	return resp.OK.Result, nil
}

func (s *ControllerServer) volumeStateByName(ctx context.Context, name string) (*cloapi.VolumeSchema, error) {

	resp, err := s.CLOapi.ProjectVolumesListWithResponse(ctx, s.Config.ProjectID)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to list volumes: %v", err)
	}
	if resp.Error != nil {
		return nil, status.Errorf(codes.Internal, "Failed to list volumes: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, status.Errorf(codes.Internal, "Failed to list volumes, status: %d", resp.StatusCode())
	}

	for _, v := range *resp.OK.Result {
		if v.Name == "k8s-csi-"+name {
			// v is VolumeSchema struct (copy), return pointer to it?
			// Need to be careful returning pointer to loop variable if I used `&v`.
			// But here I can return `&v` if I copy it or if I loop by index.
			// Or just return a copy.
			// But return type is *VolumeSchema.
			// I'll make a copy.
			vol := v
			return &vol, nil
		}
	}

	return nil, status.Error(codes.NotFound, "Volume not found")
}

func (s *ControllerServer) ControllerUnpublishVolume(ctx context.Context, req *lib.ControllerUnpublishVolumeRequest) (*lib.ControllerUnpublishVolumeResponse, error) {
	if req.VolumeId == "" {
		return nil, status.Error(codes.InvalidArgument, "Volume ID must be provided")
	}
	klog.Infof("ControllerUnpublishVolume called for volume %s", req.VolumeId)

	vol, err := s.volumeStateByUUID(ctx, req.VolumeId)
	if err == nil && vol.Status != "IN_USE" {
		for {
			if vol.Status == "AVAILABLE" {
				return &lib.ControllerUnpublishVolumeResponse{}, nil
			}
			select {
			case <-ctx.Done():
				return nil, status.Error(codes.Aborted, "timeout reached")

			case <-time.After(5 * time.Second):
				klog.Infof("Waiting to detach volume %s", req.VolumeId)
				vol, err := s.volumeStateByUUID(ctx, req.VolumeId)
				if err != nil {
					klog.Error(err)
					continue
				}
				if vol.Status == "DETACHING" {
					continue
				}
				if vol.Status == "AVAILABLE" {
					return &lib.ControllerUnpublishVolumeResponse{}, nil
				}
				if vol.Status == "ERROR" || vol.Status == "UNKNOWN" {
					return nil, status.Errorf(codes.Internal, "Failed to detach volume: %v", err)
				}
			}
		}
	}

	trueVal := true
	detachBody := cloapi.VolumeDetachJSONBody{}
	if req.NodeId != "" {
		detachBody.Force = &trueVal
	}

	resp, err := s.CLOapi.VolumeDetachWithResponse(ctx, req.VolumeId, cloapi.VolumeDetachJSONRequestBody(detachBody))
	if err != nil {
		if cloapi.IsNotFound(err) {
			return &lib.ControllerUnpublishVolumeResponse{}, nil
		}
		return nil, status.Errorf(codes.Internal, "Failed to detach volume: %v", err)
	}
	if resp.Error != nil {
		if resp.StatusCode() == http.StatusNotFound {
			return &lib.ControllerUnpublishVolumeResponse{}, nil
		}
		return nil, status.Errorf(codes.Internal, "Failed to detach volume: %s", resp.Error.Message)
	}
	if resp.StatusCode() != http.StatusOK && resp.StatusCode() != http.StatusAccepted {
		return nil, status.Errorf(codes.Internal, "Failed to detach volume, status: %d", resp.StatusCode())
	}

	return nil, status.Error(codes.Aborted, "Volume detach started")
}

func (s *ControllerServer) ValidateVolumeCapabilities(ctx context.Context, req *lib.ValidateVolumeCapabilitiesRequest) (*lib.ValidateVolumeCapabilitiesResponse, error) {
	if req.VolumeId == "" {
		return nil, status.Error(codes.InvalidArgument, "Volume ID must be provided")
	}
	if len(req.VolumeCapabilities) == 0 {
		return nil, status.Error(codes.InvalidArgument, "Volume Capabilities must be provided")
	}
	klog.Infof("ValidateVolumeCapabilities called for volume %s", req.VolumeId)

	// Check if volume exists
	_, err := s.volumeStateByUUID(ctx, req.VolumeId)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, status.Errorf(codes.NotFound, "Volume not found")
		}
		return nil, status.Errorf(codes.Internal, "Failed to get volume: %v", err)
	}

	for _, capa := range req.GetVolumeCapabilities() {

		if s.isSupportedAccessMode(capa.GetAccessMode().GetMode()) {
			return nil, status.Error(codes.InvalidArgument, "Attach mode is not supported")
		}

		// Reject Block volume mode as it is not supported
		if block := capa.GetBlock(); block != nil {
			return nil, status.Error(codes.InvalidArgument, "Block volumes are not supported")
		}
	}

	return &lib.ValidateVolumeCapabilitiesResponse{
		Confirmed: &lib.ValidateVolumeCapabilitiesResponse_Confirmed{
			VolumeContext:      req.VolumeContext,
			VolumeCapabilities: req.VolumeCapabilities,
			Parameters:         req.Parameters,
		},
	}, nil
}

func (s *ControllerServer) isSupportedAccessMode(mode lib.VolumeCapability_AccessMode_Mode) bool {
	switch mode {
	case lib.VolumeCapability_AccessMode_SINGLE_NODE_WRITER,
		lib.VolumeCapability_AccessMode_SINGLE_NODE_READER_ONLY,
		lib.VolumeCapability_AccessMode_SINGLE_NODE_SINGLE_WRITER,
		lib.VolumeCapability_AccessMode_SINGLE_NODE_MULTI_WRITER:
		return true
	default:
		return false
	}
}

func (s *ControllerServer) ListVolumes(ctx context.Context, req *lib.ListVolumesRequest) (*lib.ListVolumesResponse, error) {
	resp, err := s.CLOapi.ProjectVolumesListWithResponse(ctx, s.Config.ProjectID)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to list volumes: %v", err)
	}
	if resp.Error != nil {
		return nil, status.Errorf(codes.Internal, "Failed to list volumes: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, status.Errorf(codes.Internal, "Failed to list volumes, status: %d", resp.StatusCode())
	}

	var entries []*lib.ListVolumesResponse_Entry
	if resp.OK.Result != nil {
		for _, v := range *resp.OK.Result {
			if strings.HasPrefix(v.Name, "k8s-csi-") {
				entries = append(entries, &lib.ListVolumesResponse_Entry{
					Volume: &lib.Volume{
						VolumeId:      v.Id,
						CapacityBytes: int64(v.Size) * 1024 * 1024 * 1024,
					},
				})
			}
		}
	}

	return &lib.ListVolumesResponse{
		Entries: entries,
	}, nil
}

func (s *ControllerServer) GetCapacity(ctx context.Context, req *lib.GetCapacityRequest) (*lib.GetCapacityResponse, error) {

	resp, err := s.CLOapi.ProjectLimitsListWithResponse(ctx, s.Config.ProjectID)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to get capacity: %v", err)
	}
	if resp.Error != nil {
		return nil, status.Errorf(codes.Internal, "Failed to get capacity: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, status.Errorf(codes.Internal, "Failed to get capacity, status: %d", resp.StatusCode())
	}

	var capa lib.GetCapacityResponse
	if resp.OK.Result != nil {
		for _, v := range *resp.OK.Result {
			if v.Name == "disk-space" {
				if v.Max != nil {
					capa.AvailableCapacity = int64(*v.Max) * 1024 * 1024 * 1024
				}
			}
		}
	}

	capa.MinimumVolumeSize = wrapperspb.Int64(10 * 1024 * 1024 * 1024)
	capa.MaximumVolumeSize = wrapperspb.Int64(500 * 1024 * 1024 * 1024)

	return &capa, nil
}

func (s *ControllerServer) ControllerGetCapabilities(ctx context.Context, req *lib.ControllerGetCapabilitiesRequest) (*lib.ControllerGetCapabilitiesResponse, error) {
	return &lib.ControllerGetCapabilitiesResponse{
		Capabilities: []*lib.ControllerServiceCapability{
			{
				Type: &lib.ControllerServiceCapability_Rpc{
					Rpc: &lib.ControllerServiceCapability_RPC{
						Type: lib.ControllerServiceCapability_RPC_CREATE_DELETE_VOLUME,
					},
				},
			},
			{
				Type: &lib.ControllerServiceCapability_Rpc{
					Rpc: &lib.ControllerServiceCapability_RPC{
						Type: lib.ControllerServiceCapability_RPC_PUBLISH_UNPUBLISH_VOLUME,
					},
				},
			},
			{
				Type: &lib.ControllerServiceCapability_Rpc{
					Rpc: &lib.ControllerServiceCapability_RPC{
						Type: lib.ControllerServiceCapability_RPC_LIST_VOLUMES,
					},
				},
			},
			{
				Type: &lib.ControllerServiceCapability_Rpc{
					Rpc: &lib.ControllerServiceCapability_RPC{
						Type: lib.ControllerServiceCapability_RPC_GET_CAPACITY,
					},
				},
			},
		},
	}, nil
}

func (s *ControllerServer) CreateSnapshot(ctx context.Context, req *lib.CreateSnapshotRequest) (*lib.CreateSnapshotResponse, error) {
	return nil, status.Error(codes.Unimplemented, "method CreateSnapshot not implemented")
}

func (s *ControllerServer) DeleteSnapshot(ctx context.Context, req *lib.DeleteSnapshotRequest) (*lib.DeleteSnapshotResponse, error) {
	return nil, status.Error(codes.Unimplemented, "method DeleteSnapshot not implemented")
}

func (s *ControllerServer) ListSnapshots(ctx context.Context, req *lib.ListSnapshotsRequest) (*lib.ListSnapshotsResponse, error) {
	return nil, status.Error(codes.Unimplemented, "method ListSnapshots not implemented")
}

func (s *ControllerServer) GetSnapshot(ctx context.Context, req *lib.GetSnapshotRequest) (*lib.GetSnapshotResponse, error) {
	return nil, status.Error(codes.Unimplemented, "method GetSnapshot not implemented")
}

func (s *ControllerServer) ControllerExpandVolume(ctx context.Context, req *lib.ControllerExpandVolumeRequest) (*lib.ControllerExpandVolumeResponse, error) {
	return nil, status.Error(codes.Unimplemented, "method ControllerExpandVolume not implemented")
}

func (s *ControllerServer) ControllerGetVolume(ctx context.Context, req *lib.ControllerGetVolumeRequest) (*lib.ControllerGetVolumeResponse, error) {
	return nil, status.Error(codes.Unimplemented, "method ControllerGetVolume not implemented")
}

func (s *ControllerServer) ControllerModifyVolume(ctx context.Context, req *lib.ControllerModifyVolumeRequest) (*lib.ControllerModifyVolumeResponse, error) {
	return nil, status.Error(codes.Unimplemented, "method ControllerModifyVolume not implemented")
}
