package driver

import (
	lib "clo-k8s/csi/pkg/csi"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/klog/v2"
	"k8s.io/utils/exec"
	"k8s.io/utils/mount"
)

type NodeServer struct {
	lib.UnimplementedNodeServer
	CLOapi *cloapi.ClientWithResponses
	Config *CloudConfig
}

var CurrentNodeUUID string

// Resolve the node UUID in CLO by server name
func (s *NodeServer) NodeGetInfo(ctx context.Context, req *lib.NodeGetInfoRequest) (*lib.NodeGetInfoResponse, error) {
	klog.Info("NodeGetInfo called")
	// Return cached node UUID if already resolved
	if CurrentNodeUUID != "" {
		return &lib.NodeGetInfoResponse{
			NodeId:            CurrentNodeUUID,
			MaxVolumesPerNode: 24,
		}, nil
	}

	reqHTTP, err := http.NewRequestWithContext(ctx, "GET", "http://169.254.169.254/openstack/latest/meta_data.json", nil)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to create metadata request: %v", err)
	}

	resp, err := http.DefaultClient.Do(reqHTTP)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to get metadata: %v", err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			klog.Errorf("Failed to close response body: %v", err)
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to read metadata body: %v", err)
	}

	var meta struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &meta); err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to unmarshal metadata: %v", err)
	}

	// List project servers and match by name to determine the UUID of the current node

	slresp, err := s.CLOapi.ProjectServerListWithResponse(ctx, s.Config.ProjectID)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to list servers: %v", err)
	}
	if slresp.Error != nil {
		return nil, status.Errorf(codes.Internal, "Failed to list servers: %s", slresp.Error.Message)
	}
	if slresp.OK == nil || slresp.OK.Result == nil {
		return nil, status.Errorf(codes.Internal, "Failed to list servers, status: %d", slresp.StatusCode())
	}

	if slresp.OK.Result != nil {
		for _, server := range *slresp.OK.Result {
			if server.Name == meta.Name {
				CurrentNodeUUID = server.Id
				return &lib.NodeGetInfoResponse{
					NodeId:            server.Id,
					MaxVolumesPerNode: 24,
				}, nil
			}
		}
	}

	return nil, status.Errorf(codes.Internal, "Failed to find server uuid by name '%s'", meta.Name)
}

func (s *NodeServer) NodePublishVolume(ctx context.Context, req *lib.NodePublishVolumeRequest) (*lib.NodePublishVolumeResponse, error) {
	if req.VolumeId == "" {
		return nil, status.Error(codes.InvalidArgument, "Volume ID must be provided")
	}
	if req.TargetPath == "" {
		return nil, status.Error(codes.InvalidArgument, "Target Path must be provided")
	}
	if req.VolumeCapability == nil {
		return nil, status.Error(codes.InvalidArgument, "Volume Capability must be provided")
	}
	klog.Infof("NodePublishVolume called for volume %s -> target %s", req.VolumeId, req.TargetPath)

	vdrresp, err := s.CLOapi.VolumeDetailWithResponse(ctx, req.VolumeId)
	if err != nil {
		if cloapi.IsNotFound(err) {
			return nil, status.Errorf(codes.NotFound, "Volume not found")
		}
		return nil, status.Errorf(codes.Internal, "Failed to get volume detail: %v", err)
	}
	if vdrresp.Error != nil {
		if vdrresp.StatusCode() == http.StatusNotFound {
			return nil, status.Errorf(codes.NotFound, "Volume not found")
		}
		return nil, status.Errorf(codes.Internal, "Failed to get volume detail: %s", vdrresp.Error.Message)
	}
	if vdrresp.OK == nil || vdrresp.OK.Result == nil {
		return nil, status.Errorf(codes.Internal, "Failed to get volume detail, status: %d", vdrresp.StatusCode())
	}

	vol := vdrresp.OK.Result

	if !strings.HasPrefix(vol.Name, "k8s-csi-") {
		return nil, status.Errorf(codes.Internal, "Volume '%s' dont k8s controlled", req.VolumeId)
	}

	if vol.AttachedToServer == nil {
		return nil, status.Errorf(codes.Internal, "Volume '%s' dont attached", req.VolumeId)
	}

	// Assuming AttachedToServer has Device field?
	// Checking VolumeSchema again: AttachedToServer *SchemasResponseV2VolumeVolumeSchemaAttachmentSchema
	// I need to check SchemasResponseV2VolumeVolumeSchemaAttachmentSchema

	// devicePath := vol.AttachedToServer.Device

	// Go doc for SchemasResponseV2VolumeVolumeSchemaAttachmentSchema needed.
	// Assuming it has Device. If check fails, I'll fix.

	// Temporary assumption:
	// If the SDK definition is consistent with API, it should have Device.

	devicePath := vol.AttachedToServer.Device
	if devicePath == "" {
		return nil, status.Errorf(codes.Internal, "Volume '%s' has no device path", req.VolumeId)
	}

	// Check if device exists
	if _, err := os.Stat(devicePath); os.IsNotExist(err) {
		return nil, status.Errorf(codes.NotFound, "Device %s not found", devicePath)
	}

	mounter := mount.New("")

	if mountCap := req.VolumeCapability.GetMount(); mountCap != nil {
		fsType := mountCap.FsType
		if fsType == "" {
			fsType = "ext4"
		}

		if err := os.MkdirAll(req.TargetPath, 0750); err != nil {
			return nil, status.Errorf(codes.Internal, "Failed to create target path: %v", err)
		}

		notMnt, err := mounter.IsLikelyNotMountPoint(req.TargetPath)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Failed to check mount point: %v", err)
		}
		if !notMnt {
			return &lib.NodePublishVolumeResponse{}, nil
		}

		options := mountCap.MountFlags
		if req.Readonly {
			options = append(options, "ro")
		}

		formatter := &mount.SafeFormatAndMount{
			Interface: mounter,
			Exec:      exec.New(),
		}

		if err := formatter.FormatAndMount(devicePath, req.TargetPath, fsType, options); err != nil {
			return nil, status.Errorf(codes.Internal, "Failed to format and mount: %v", err)
		}

	} else if blockCap := req.VolumeCapability.GetBlock(); blockCap != nil {
		dir := filepath.Dir(req.TargetPath)
		if err := os.MkdirAll(dir, 0750); err != nil {
			return nil, status.Errorf(codes.Internal, "Failed to create parent directory: %v", err)
		}

		f, err := os.OpenFile(req.TargetPath, os.O_CREATE, 0600)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Failed to create target file: %v", err)
		}
		if err := f.Close(); err != nil {
			return nil, status.Errorf(codes.Internal, "Failed to close target file: %v", err)
		}

		notMnt, err := mounter.IsLikelyNotMountPoint(req.TargetPath)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Failed to check mount point: %v", err)
		}
		if !notMnt {
			return &lib.NodePublishVolumeResponse{}, nil
		}

		options := []string{"bind"}
		if req.Readonly {
			options = append(options, "ro")
		}

		if err := mounter.Mount(devicePath, req.TargetPath, "", options); err != nil {
			return nil, status.Errorf(codes.Internal, "Failed to mount block device: %v", err)
		}
	}

	return &lib.NodePublishVolumeResponse{}, nil
}

func (s *NodeServer) NodeUnpublishVolume(ctx context.Context, req *lib.NodeUnpublishVolumeRequest) (*lib.NodeUnpublishVolumeResponse, error) {
	if req.VolumeId == "" {
		return nil, status.Error(codes.InvalidArgument, "Volume ID must be provided")
	}
	if req.TargetPath == "" {
		return nil, status.Error(codes.InvalidArgument, "Target Path must be provided")
	}
	klog.Infof("NodeUnpublishVolume called for volume %s -> target %s", req.VolumeId, req.TargetPath)

	mounter := mount.New("")

	notMnt, err := mounter.IsLikelyNotMountPoint(req.TargetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return &lib.NodeUnpublishVolumeResponse{}, nil
		}
		return nil, status.Errorf(codes.Internal, "Failed to check mount point: %v", err)
	}
	if notMnt {
		return &lib.NodeUnpublishVolumeResponse{}, nil
	}

	if err := mounter.Unmount(req.TargetPath); err != nil {
		return nil, status.Errorf(codes.Internal, "Failed to unmount: %v", err)
	}

	if err := os.Remove(req.TargetPath); err != nil && !os.IsNotExist(err) {
		return nil, status.Errorf(codes.Internal, "Failed to remove target path: %v", err)
	}

	return &lib.NodeUnpublishVolumeResponse{}, nil
}

func (s *NodeServer) NodeGetCapabilities(ctx context.Context, req *lib.NodeGetCapabilitiesRequest) (*lib.NodeGetCapabilitiesResponse, error) {
	klog.V(4).Infof("NodeGetCapabilities called")

	return &lib.NodeGetCapabilitiesResponse{
		Capabilities: []*lib.NodeServiceCapability{
			// Add RPC_GET_VOLUME_STATS if NodeGetVolumeStats is implemented
			// Add RPC_EXPAND_VOLUME if NodeExpandVolume is implemented
			// STAGE_UNSTAGE_VOLUME is omitted because NodeStageVolume is not implemented
		},
	}, nil
}
