package server

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"google.golang.org/protobuf/types/known/durationpb"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	bootstraputil "k8s.io/cluster-bootstrap/token/util"
	"k8s.io/klog/v2"

	"clo-k8s/ca/internal/config"
	pb "clo-k8s/ca/pkg/externalgrpc"
)

type cachedNodeGroup struct {
	nodeGroup  *pb.NodeGroup
	expiration time.Time
}

type cachedTargetSize struct {
	size       int32
	expiration time.Time
}

const cacheTTL = 10 * time.Minute
const targetSizeCacheTTL = 15 * time.Second
const errorCacheTTL = 1 * time.Minute

type externalGrpcServer struct {
	pb.UnimplementedCloudProviderServer
	cloApi    *cloapi.ClientWithResponses
	config    *config.CloudConfig
	k8sClient kubernetes.Interface

	projectLimit     int32
	projectLimitTime time.Time

	nodeGroupCache  map[string]cachedNodeGroup
	targetSizeCache map[string]cachedTargetSize
	cacheMutex      sync.RWMutex
}

func New(cloApi *cloapi.ClientWithResponses, config *config.CloudConfig) *externalGrpcServer {
	// Initialize in-cluster k8s client
	k8sConfig, err := rest.InClusterConfig()
	var k8sClient kubernetes.Interface
	if err == nil {
		k8sClient, err = kubernetes.NewForConfig(k8sConfig)
		if err != nil {
			klog.Errorf("Error creating k8s client: %v", err)
		}
	} else {
		klog.Errorf("Error getting in-cluster config: %v", err)
	}

	return &externalGrpcServer{
		cloApi:          cloApi,
		config:          config,
		k8sClient:       k8sClient,
		projectLimit:    5, // Default limit
		nodeGroupCache:  make(map[string]cachedNodeGroup),
		targetSizeCache: make(map[string]cachedTargetSize),
	}
}

var supportedNodeGroups = []struct {
	ID             string
	Vcpus          int
	TotalRam       int
	AllocatableRam int
}{
	{"4vCPU-4GB", 4, 4096, 3386},
}

const nodeNamePrefix = "k8s-worker-"
const (
	defaultAutoscalerImageDistribution = "ubuntu"
	defaultAutoscalerImageVersion      = "26"
)

func (s *externalGrpcServer) resolveAutoscalerImageID(ctx context.Context) (string, error) {
	if s.config.CAimage != "" {
		return s.config.CAimage, nil
	}

	targetDist := strings.TrimSpace(s.config.CAimageDistribution)
	if targetDist == "" {
		targetDist = defaultAutoscalerImageDistribution
	}
	targetVer := strings.TrimSpace(s.config.CAimageVersion)
	if targetVer == "" {
		targetVer = defaultAutoscalerImageVersion
	}

	resp, err := s.cloApi.ProjectImagesListWithResponse(ctx, s.config.ProjectID)
	if err != nil {
		return "", fmt.Errorf("failed to list project images: %w", err)
	}
	if resp.Error != nil {
		return "", fmt.Errorf("failed to list project images: %s (%s)", resp.Error.Message, resp.Error.Description)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return "", fmt.Errorf("failed to list project images, status: %d", resp.StatusCode())
	}

	targetVerLower := strings.ToLower(targetVer)
	var prefixMatch *cloapi.SchemasResponseV2ImageImageSchema

	for i := range *resp.OK.Result {
		img := &(*resp.OK.Result)[i]
		dist := strings.TrimSpace(img.OperationSystem.Distribution)
		if !strings.EqualFold(dist, targetDist) {
			continue
		}

		ver := strings.TrimSpace(img.OperationSystem.Version)
		if strings.EqualFold(ver, targetVer) {
			klog.Infof("Resolved autoscaler image %q (%s %s) -> ID %s", img.Name, dist, ver, img.Id)
			return img.Id, nil
		}

		verLower := strings.ToLower(ver)
		if prefixMatch == nil && verLower != "" &&
			(strings.HasPrefix(verLower, targetVerLower+".") || strings.HasPrefix(targetVerLower, verLower+".")) {
			prefixMatch = img
		}
	}

	if prefixMatch != nil {
		klog.Infof("Resolved autoscaler image %q (%s %s, prefix match for %s %s) -> ID %s",
			prefixMatch.Name, prefixMatch.OperationSystem.Distribution, prefixMatch.OperationSystem.Version,
			targetDist, targetVer, prefixMatch.Id)
		return prefixMatch.Id, nil
	}

	return "", fmt.Errorf("autoscaler image (distribution=%q, version=%q) not found in project %s", targetDist, targetVer, s.config.ProjectID)
}

func (s *externalGrpcServer) getProjectServerLimit(ctx context.Context) int32 {
	s.cacheMutex.RLock()
	if time.Since(s.projectLimitTime) < cacheTTL {
		limit := s.projectLimit
		s.cacheMutex.RUnlock()
		return limit
	}
	s.cacheMutex.RUnlock()

	s.cacheMutex.Lock()
	defer s.cacheMutex.Unlock()

	// Double check inside lock
	if time.Since(s.projectLimitTime) < cacheTTL {
		return s.projectLimit
	}

	resp, err := s.cloApi.ProjectLimitsListWithResponse(ctx, s.config.ProjectID)
	if err != nil {
		klog.Errorf("failed to get project limits: %v", err)
		// On error, we keep old limit but refresh timer with a shorter TTL to retry soon
		s.projectLimitTime = time.Now().Add(-cacheTTL + 1*time.Minute)
		return s.projectLimit
	}
	if resp.Error != nil {
		klog.Errorf("failed to get project limits: %s (%s)", resp.Error.Message, resp.Error.Description)
		s.projectLimitTime = time.Now().Add(-cacheTTL + 1*time.Minute)
		return s.projectLimit
	}
	if resp.OK == nil || resp.OK.Result == nil {
		klog.Errorf("failed to get project limits, status: %d", resp.StatusCode())
		s.projectLimitTime = time.Now().Add(-cacheTTL + 1*time.Minute)
		return s.projectLimit
	}

	for _, limit := range *resp.OK.Result {
		if limit.Name == "servers" {
			if limit.Max != nil {
				s.projectLimit = int32(*limit.Max)
				s.projectLimitTime = time.Now()
			}
			break
		}
	}

	return s.projectLimit
}

func (s *externalGrpcServer) createJoinToken(ctx context.Context) (string, error) {
	if s.k8sClient == nil {
		return "", errors.New("k8s client is not initialized")
	}

	// Try to find an existing valid token
	secrets, err := s.k8sClient.CoreV1().Secrets("kube-system").List(ctx, metav1.ListOptions{
		FieldSelector: "type=bootstrap.kubernetes.io/token",
	})
	if err != nil {
		return "", fmt.Errorf("failed to list bootstrap tokens: %v", err)
	}

	for _, secret := range secrets.Items {
		// Only reuse tokens that are enabled for both node authentication and cluster-info JWS signing.
		// kubeadm creates auxiliary bootstrap tokens (e.g. for kubeadm-certs TTL) without these usages.
		if string(secret.Data["usage-bootstrap-authentication"]) != "true" ||
			string(secret.Data["usage-bootstrap-signing"]) != "true" {
			continue
		}

		id := string(secret.Data["token-id"])
		sec := string(secret.Data["token-secret"])
		if id == "" || sec == "" {
			continue
		}

		// Check expiration
		expiration, ok := secret.Data["expiration"]
		valid := false
		if ok {
			t, err := time.Parse(time.RFC3339, string(expiration))
			if err == nil && t.After(time.Now().Add(10*time.Minute)) {
				valid = true
			}
		} else {
			valid = true
		}

		if valid {
			// Check if auth-extra-groups is set correctly
			groups := string(secret.Data["auth-extra-groups"])
			neededGroup := "system:bootstrappers:kubeadm:default-node-token"
			if groups != neededGroup {
				if secret.Data == nil {
					secret.Data = make(map[string][]byte)
				}
				secret.Data["auth-extra-groups"] = []byte(neededGroup)
				_, err := s.k8sClient.CoreV1().Secrets("kube-system").Update(ctx, &secret, metav1.UpdateOptions{})
				if err != nil {
					klog.Errorf("failed to update bootstrap token secret groups: %v", err)
					// Try next token or continue
					continue
				}
				klog.Infof("Updated bootstrap token %s with extra groups", secret.Name)
			}

			return fmt.Sprintf("%s.%s", id, sec), nil
		}
	}

	// No valid token found, create a new one
	tokenStr, err := bootstraputil.GenerateBootstrapToken()
	if err != nil {
		return "", fmt.Errorf("failed to generate bootstrap token string: %v", err)
	}

	parts := strings.Split(tokenStr, ".")
	if len(parts) != 2 {
		return "", fmt.Errorf("generated token has invalid format")
	}
	tokenID := parts[0]
	tokenSecret := parts[1]

	expiration := time.Now().Add(24 * time.Hour).Format(time.RFC3339)

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("bootstrap-token-%s", tokenID),
			Namespace: "kube-system",
		},
		Type: "bootstrap.kubernetes.io/token",
		StringData: map[string]string{
			"token-id":                       tokenID,
			"token-secret":                   tokenSecret,
			"expiration":                     expiration,
			"usage-bootstrap-authentication": "true",
			"usage-bootstrap-signing":        "true",
			"auth-extra-groups":              "system:bootstrappers:kubeadm:default-node-token",
			"description":                    "Token created by cluster-autoscaler-provider",
		},
	}

	_, err = s.k8sClient.CoreV1().Secrets("kube-system").Create(ctx, secret, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("failed to create bootstrap token secret: %v", err)
	}

	return tokenStr, nil
}

func (s *externalGrpcServer) getControlPlaneEndpoint(ctx context.Context) (string, error) {
	if s.config.ControlPlaneEndpoint != "" {
		return s.config.ControlPlaneEndpoint, nil
	}

	if s.k8sClient == nil {
		return "", errors.New("k8s client is not initialized")
	}

	nodes, err := s.k8sClient.CoreV1().Nodes().List(ctx, metav1.ListOptions{
		LabelSelector: "node-role.kubernetes.io/control-plane",
	})
	if err != nil {
		return "", fmt.Errorf("failed to list control-plane nodes: %v", err)
	}

	if len(nodes.Items) == 0 {
		// Fallback for older clusters
		nodes, err = s.k8sClient.CoreV1().Nodes().List(ctx, metav1.ListOptions{
			LabelSelector: "node-role.kubernetes.io/master",
		})
		if err != nil {
			return "", fmt.Errorf("failed to list master nodes: %v", err)
		}
	}

	if len(nodes.Items) == 0 {
		return "", errors.New("no control-plane nodes found")
	}

	// Use the first found node
	for _, addr := range nodes.Items[0].Status.Addresses {
		if addr.Type == corev1.NodeInternalIP {
			return addr.Address, nil
		}
	}

	return "", errors.New("control-plane node has no InternalIP")
}

// CloudProvider methods

func (s *externalGrpcServer) NodeGroups(ctx context.Context, req *pb.NodeGroupsRequest) (*pb.NodeGroupsResponse, error) {
	klog.Infof("NodeGroups called")
	limit := s.getProjectServerLimit(ctx)

	var groups []*pb.NodeGroup
	for _, ng := range supportedNodeGroups {
		groups = append(groups, &pb.NodeGroup{
			Id:      ng.ID,
			MinSize: 0,
			MaxSize: limit,
			Debug:   fmt.Sprintf("%d vCPU, %dGib TotalRam", ng.Vcpus, ng.TotalRam/1024),
		})
	}
	return &pb.NodeGroupsResponse{NodeGroups: groups}, nil
}

func (s *externalGrpcServer) NodeGroupForNode(ctx context.Context, req *pb.NodeGroupForNodeRequest) (*pb.NodeGroupForNodeResponse, error) {
	klog.Infof("NodeGroupForNode called for node %s", req.Node.ProviderID)
	providerID := req.Node.ProviderID

	s.cacheMutex.RLock()
	if entry, ok := s.nodeGroupCache[providerID]; ok {
		if time.Now().Before(entry.expiration) {
			s.cacheMutex.RUnlock()
			return &pb.NodeGroupForNodeResponse{NodeGroup: entry.nodeGroup}, nil
		}
	}
	s.cacheMutex.RUnlock()

	parts := strings.Split(providerID, "://")
	if len(parts) != 2 {
		return &pb.NodeGroupForNodeResponse{}, nil
	}
	serverID := parts[1]

	resp, err := s.cloApi.ServerDetailWithResponse(ctx, serverID)
	if err != nil {
		if cloapi.IsNotFound(err) {
			// Cache negative result
			s.cacheMutex.Lock()
			s.nodeGroupCache[providerID] = cachedNodeGroup{
				nodeGroup:  nil,
				expiration: time.Now().Add(cacheTTL),
			}
			s.cacheMutex.Unlock()
			return &pb.NodeGroupForNodeResponse{}, nil
		}
		if apiErr, ok := cloapi.AsApiError(err); ok {
			// For other API errors, cache with shorter TTL
			s.cacheMutex.Lock()
			s.nodeGroupCache[providerID] = cachedNodeGroup{
				nodeGroup:  nil,
				expiration: time.Now().Add(errorCacheTTL),
			}
			s.cacheMutex.Unlock()
			return nil, fmt.Errorf("failed to get server details: %w", apiErr)
		}
		return nil, err
	}
	if resp.Error != nil {
		if resp.StatusCode() == http.StatusNotFound {
			// Cache negative result
			s.cacheMutex.Lock()
			s.nodeGroupCache[providerID] = cachedNodeGroup{
				nodeGroup:  nil,
				expiration: time.Now().Add(cacheTTL),
			}
			s.cacheMutex.Unlock()
			return &pb.NodeGroupForNodeResponse{}, nil
		}
		// For other API errors, cache with shorter TTL
		s.cacheMutex.Lock()
		s.nodeGroupCache[providerID] = cachedNodeGroup{
			nodeGroup:  nil,
			expiration: time.Now().Add(errorCacheTTL),
		}
		s.cacheMutex.Unlock()
		return nil, fmt.Errorf("failed to get server details: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		// Unexpected response structure, cache briefly
		s.cacheMutex.Lock()
		s.nodeGroupCache[providerID] = cachedNodeGroup{
			nodeGroup:  nil,
			expiration: time.Now().Add(errorCacheTTL),
		}
		s.cacheMutex.Unlock()
		return nil, fmt.Errorf("failed to get server details, status: %d", resp.StatusCode())
	}

	server := resp.OK.Result

	if !strings.HasPrefix(strings.ToLower(server.Name), nodeNamePrefix) {
		// Cache negative result for nodes we don't manage (e.g. control-plane)
		s.cacheMutex.Lock()
		s.nodeGroupCache[providerID] = cachedNodeGroup{
			nodeGroup:  nil,
			expiration: time.Now().Add(cacheTTL),
		}
		s.cacheMutex.Unlock()

		return &pb.NodeGroupForNodeResponse{}, nil
	}

	if server.Flavor == nil {
		klog.Warningf("Server %s (ID: %s) has nil flavor", server.Name, serverID)
		return &pb.NodeGroupForNodeResponse{}, nil
	}

	for _, ng := range supportedNodeGroups {
		if server.Flavor.Vcpus == ng.Vcpus && server.Flavor.Ram == ng.TotalRam/1024 {
			nodeGroup := &pb.NodeGroup{
				Id:      ng.ID,
				MinSize: 0,
				MaxSize: s.getProjectServerLimit(ctx),
				Debug:   fmt.Sprintf("%d vCPU, %dGib TotalRam", ng.Vcpus, ng.TotalRam/1024),
			}

			s.cacheMutex.Lock()
			s.nodeGroupCache[providerID] = cachedNodeGroup{
				nodeGroup:  nodeGroup,
				expiration: time.Now().Add(cacheTTL),
			}
			s.cacheMutex.Unlock()

			return &pb.NodeGroupForNodeResponse{
				NodeGroup: nodeGroup,
			}, nil
		}
	}

	klog.Warningf("Server %s (ID: %s) does not match any node group flavor. Server Flavor: vCPU=%d, RAM=%d. Supported groups: %+v",
		server.Name, serverID, server.Flavor.Vcpus, server.Flavor.Ram, supportedNodeGroups)

	// Cache negative result (no group found)
	s.cacheMutex.Lock()
	s.nodeGroupCache[providerID] = cachedNodeGroup{
		nodeGroup:  nil,
		expiration: time.Now().Add(cacheTTL),
	}
	s.cacheMutex.Unlock()

	return &pb.NodeGroupForNodeResponse{}, nil
}

func (s *externalGrpcServer) PricingNodePrice(ctx context.Context, req *pb.PricingNodePriceRequest) (*pb.PricingNodePriceResponse, error) {
	klog.Infof("PricingNodePrice called")
	return &pb.PricingNodePriceResponse{}, nil
}

func (s *externalGrpcServer) PricingPodPrice(ctx context.Context, req *pb.PricingPodPriceRequest) (*pb.PricingPodPriceResponse, error) {
	klog.Infof("PricingPodPrice called")
	return &pb.PricingPodPriceResponse{}, nil
}

func (s *externalGrpcServer) GPULabel(ctx context.Context, req *pb.GPULabelRequest) (*pb.GPULabelResponse, error) {
	klog.Infof("GPULabel called")
	return &pb.GPULabelResponse{}, nil
}

func (s *externalGrpcServer) GetAvailableGPUTypes(ctx context.Context, req *pb.GetAvailableGPUTypesRequest) (*pb.GetAvailableGPUTypesResponse, error) {
	klog.Infof("GetAvailableGPUTypes called")
	return &pb.GetAvailableGPUTypesResponse{}, nil
}

func (s *externalGrpcServer) Cleanup(ctx context.Context, req *pb.CleanupRequest) (*pb.CleanupResponse, error) {
	klog.Infof("Cleanup called")
	return &pb.CleanupResponse{}, nil
}

func (s *externalGrpcServer) Refresh(ctx context.Context, req *pb.RefreshRequest) (*pb.RefreshResponse, error) {
	klog.Infof("Refresh called")
	return &pb.RefreshResponse{}, nil
}

// NodeGroup methods

func (s *externalGrpcServer) NodeGroupTargetSize(ctx context.Context, req *pb.NodeGroupTargetSizeRequest) (*pb.NodeGroupTargetSizeResponse, error) {
	klog.Infof("NodeGroupTargetSize called for group %s", req.Id)

	s.cacheMutex.RLock()
	if entry, ok := s.targetSizeCache[req.Id]; ok {
		if time.Now().Before(entry.expiration) {
			s.cacheMutex.RUnlock()
			return &pb.NodeGroupTargetSizeResponse{TargetSize: entry.size}, nil
		}
	}
	s.cacheMutex.RUnlock()

	found := false
	for _, ng := range supportedNodeGroups {
		if ng.ID == req.Id {
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("node group %s not found", req.Id)
	}

	resp, err := s.cloApi.ProjectServerListWithResponse(ctx, s.config.ProjectID)
	if err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("failed to list servers: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, fmt.Errorf("failed to list servers, status: %d", resp.StatusCode())
	}

	count := 0
	for _, srv := range *resp.OK.Result {
		// Exclude DELETING nodes from target size
		if strings.HasPrefix(srv.Name, nodeNamePrefix) &&
			srv.Status != "DELETING" {
			count++
		}
	}

	s.cacheMutex.Lock()
	s.targetSizeCache[req.Id] = cachedTargetSize{
		size:       int32(count),
		expiration: time.Now().Add(targetSizeCacheTTL),
	}
	s.cacheMutex.Unlock()

	return &pb.NodeGroupTargetSizeResponse{TargetSize: int32(count)}, nil
}

func (s *externalGrpcServer) NodeGroupIncreaseSize(ctx context.Context, req *pb.NodeGroupIncreaseSizeRequest) (*pb.NodeGroupIncreaseSizeResponse, error) {
	klog.Infof("NodeGroupIncreaseSize called for group %s with delta %d", req.Id, req.Delta)

	s.cacheMutex.Lock()
	delete(s.targetSizeCache, req.Id)
	s.cacheMutex.Unlock()

	var targetVcpus, targetRam int
	found := false
	for _, ng := range supportedNodeGroups {
		if ng.ID == req.Id {
			targetVcpus = ng.Vcpus
			targetRam = ng.TotalRam
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("node group %s not found", req.Id)
	}

	klog.Errorf("Node group %s found with target vcpus: %d, target ram: %d", req.Id, targetVcpus, targetRam)

	// Get join token from k8s
	joinToken, err := s.createJoinToken(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get join token: %v", err)
	}

	cpEndpoint, err := s.getControlPlaneEndpoint(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get control plane endpoint: %v", err)
	}

	imageID, err := s.resolveAutoscalerImageID(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve autoscaler image: %v", err)
	}

	// Prepare cloud-config
	cloudConfigTemplate := `#cloud-config
packages:
  - wget

runcmd:
    - [ wget, "%s", -O, /root/bootstrap.sh ]
    - [ bash, /root/bootstrap.sh, --cloud-provider=external ]
    - [ kubeadm, join, %s:6443, --token, %s, --discovery-token-unsafe-skip-ca-verification ]
`
	cloudConfig := fmt.Sprintf(cloudConfigTemplate, s.config.BootstrapUrl, cpEndpoint, joinToken)
	userData := base64.StdEncoding.EncodeToString([]byte(cloudConfig))

	trueVal := true
	volumeType := "volume"

	for i := 0; i < int(req.Delta); i++ {
		// Generate unique name with prefix
		name := fmt.Sprintf("%s%s-%d-%d", nodeNamePrefix, req.Id, time.Now().UnixNano(), i)

		body := cloapi.ServerCreateJSONBody{
			Name: name,
			Flavor: struct {
				CpuType *string `json:"cpu_type,omitempty"`
				Ram     int     `json:"ram"`
				Vcpus   int     `json:"vcpus"`
			}{
				Vcpus: targetVcpus,
				Ram:   targetRam / 1024,
			},
			Image:    &imageID,
			UserData: &userData,
			Storages: &[]struct {
				Bootable    *bool   `json:"bootable,omitempty"`
				Size        int     `json:"size"`
				StorageType *string `json:"storage_type,omitempty"`
			}{
				{
					Size:        20,
					Bootable:    &trueVal,
					StorageType: &volumeType,
				},
			},
		}

		resp, err := s.cloApi.ServerCreateWithResponse(ctx, s.config.ProjectID, cloapi.ServerCreateJSONRequestBody(body))
		if err != nil {
			return nil, err
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("failed to create server: %s", resp.Error.Message)
		}
		if resp.OK == nil || resp.OK.Result == nil {
			return nil, fmt.Errorf("failed to create server, status: %d", resp.StatusCode())
		}
	}

	return &pb.NodeGroupIncreaseSizeResponse{}, nil
}

func (s *externalGrpcServer) NodeGroupDeleteNodes(ctx context.Context, req *pb.NodeGroupDeleteNodesRequest) (*pb.NodeGroupDeleteNodesResponse, error) {
	klog.Infof("NodeGroupDeleteNodes called for group %s with %d nodes", req.Id, len(req.Nodes))

	s.cacheMutex.Lock()
	delete(s.targetSizeCache, req.Id)
	s.cacheMutex.Unlock()

	for _, node := range req.Nodes {
		klog.Infof("Requesting deletion of node: %s", node.ProviderID)

		s.cacheMutex.Lock()
		delete(s.nodeGroupCache, node.ProviderID)
		s.cacheMutex.Unlock()

		parts := strings.Split(node.ProviderID, "://")
		if len(parts) != 2 {
			continue
		}
		serverID := parts[1]

		// Fetch server details to get attached resources (IPs, Volumes)
		resp, err := s.cloApi.ServerDetailWithResponse(ctx, serverID)
		if err != nil {
			if cloapi.IsNotFound(err) {
				continue
			}
			klog.Errorf("Failed to get details for node %s: %v", serverID, err)
			continue
		}
		if resp.Error != nil {
			if resp.StatusCode() == http.StatusNotFound {
				continue
			}
			klog.Errorf("Failed to get details for node %s: %s", serverID, resp.Error.Message)
			continue
		}
		if resp.OK == nil || resp.OK.Result == nil {
			klog.Errorf("Failed to get details for node %s, status: %d", serverID, resp.StatusCode())
			continue
		}

		server := resp.OK.Result

		var toDelete []string
		var lookupFailed bool

		if server.DiskData != nil {
			for _, dsk := range *server.DiskData {
				if dsk.StorageType == "volume" {
					volResp, err := s.cloApi.VolumeDetailWithResponse(ctx, dsk.Id)
					if err != nil {
						klog.Errorf("Failed to get volume details for disk %s on node %s: %v", dsk.Id, serverID, err)
						lookupFailed = true
						break
					}
					if volResp.Error != nil {
						klog.Errorf("Failed to get volume details for disk %s on node %s: %s", dsk.Id, serverID, volResp.Error.Message)
						lookupFailed = true
						break
					}
					if volResp.OK == nil || volResp.OK.Result == nil {
						klog.Errorf("Failed to get volume details for disk %s on node %s, status: %d", dsk.Id, serverID, volResp.StatusCode())
						lookupFailed = true
						break
					}

					if volResp.OK.Result != nil && volResp.OK.Result.Bootable {
						toDelete = append(toDelete, dsk.Id)
					}
				}
			}
		}

		if lookupFailed {
			continue
		}

		var delBody cloapi.ServerDeleteJSONRequestBody
		if server.Addresses != nil {
			var delAddrs cloapi.ServerDeleteJSONBody_DeleteAddresses
			if err := delAddrs.FromServerDeleteJSONBodyDeleteAddresses0(*server.Addresses); err != nil {
				klog.Errorf("Failed to encode delete_addresses for node %s: %v", serverID, err)
				continue
			}
			delBody.DeleteAddresses = &delAddrs
		}
		if len(toDelete) > 0 {
			var delVols cloapi.ServerDeleteJSONBody_DeleteVolumes
			if err := delVols.FromServerDeleteJSONBodyDeleteVolumes0(toDelete); err != nil {
				klog.Errorf("Failed to encode delete_volumes for node %s: %v", serverID, err)
				continue
			}
			delBody.DeleteVolumes = &delVols
		}

		delResp, err := s.cloApi.ServerDeleteWithResponse(ctx, serverID, delBody)
		if err != nil {
			if cloapi.IsNotFound(err) {
				continue
			}
			klog.Errorf("Failed to delete node %s: %v", serverID, err)
			continue
		}

		if delResp.Error != nil {
			if delResp.StatusCode() == http.StatusNotFound {
				continue
			}
			klog.Errorf("Failed to delete node %s: %s", serverID, delResp.Error.Message)
			continue
		}
		if delResp.StatusCode() != http.StatusOK && delResp.StatusCode() != http.StatusNoContent {
			klog.Errorf("Failed to delete node %s, status: %d", serverID, delResp.StatusCode())
			continue
		}
	}
	return &pb.NodeGroupDeleteNodesResponse{}, nil
}

func (s *externalGrpcServer) NodeGroupDecreaseTargetSize(ctx context.Context, req *pb.NodeGroupDecreaseTargetSizeRequest) (*pb.NodeGroupDecreaseTargetSizeResponse, error) {
	klog.Infof("NodeGroupDecreaseTargetSize called for group %s with delta %d", req.Id, req.Delta)
	return &pb.NodeGroupDecreaseTargetSizeResponse{}, nil
}

func (s *externalGrpcServer) NodeGroupNodes(ctx context.Context, req *pb.NodeGroupNodesRequest) (*pb.NodeGroupNodesResponse, error) {
	klog.Infof("NodeGroupNodes called for group %s", req.Id)
	var targetVcpus, targetRam int
	found := false
	for _, ng := range supportedNodeGroups {
		if ng.ID == req.Id {
			targetVcpus = ng.Vcpus
			targetRam = ng.TotalRam
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("node group %s not found", req.Id)
	}

	resp, err := s.cloApi.ProjectServerListWithResponse(ctx, s.config.ProjectID)
	if err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("failed to list servers: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, fmt.Errorf("failed to list servers, status: %d", resp.StatusCode())
	}

	var instances []*pb.Instance
	for _, srv := range *resp.OK.Result {
		// Filter by name prefix
		if !strings.HasPrefix(strings.ToLower(srv.Name), nodeNamePrefix) {
			continue
		}

		// Filter deleted nodes
		if srv.Status == "DELETED" {
			continue
		}

		if srv.Flavor == nil {
			klog.Warningf("Node %s skipped due to nil flavor", srv.Name)
			continue
		}

		if srv.Flavor.Vcpus != targetVcpus || srv.Flavor.Ram != targetRam/1024 {
			klog.Warningf("Node %s skipped due to flavor mismatch. Expected: vCPU=%d, RAM=%dGB. Actual: vCPU=%d, RAM=%dGB",
				srv.Name, targetVcpus, targetRam/1024, srv.Flavor.Vcpus, srv.Flavor.Ram)
			continue
		}

		providerID := fmt.Sprintf("clo://%s", srv.Id)
		status := &pb.InstanceStatus{
			InstanceState: pb.InstanceStatus_instanceRunning,
		}
		switch srv.Status {
		case "BUILD", "CREATING":
			status.InstanceState = pb.InstanceStatus_instanceCreating
		case "DELETING":
			status.InstanceState = pb.InstanceStatus_instanceDeleting
		}

		instances = append(instances, &pb.Instance{
			Id:     providerID,
			Status: status,
		})
	}

	return &pb.NodeGroupNodesResponse{Instances: instances}, nil
}

func (s *externalGrpcServer) NodeGroupTemplateNodeInfo(ctx context.Context, req *pb.NodeGroupTemplateNodeInfoRequest) (*pb.NodeGroupTemplateNodeInfoResponse, error) {
	klog.Infof("NodeGroupTemplateNodeInfo called for group %s", req.Id)
	var targetVcpus, targetRam, allocatableRam int
	found := false
	for _, ng := range supportedNodeGroups {
		if ng.ID == req.Id {
			targetVcpus = ng.Vcpus
			targetRam = ng.TotalRam
			allocatableRam = ng.AllocatableRam
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("node group %s not found", req.Id)
	}
	cpuAllocatableValue := int64(targetVcpus)*1000 - 250
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: fmt.Sprintf("%s-template", req.Id),
			Labels: map[string]string{
				"node.kubernetes.io/instance-type": req.Id,
			},
		},
		Status: corev1.NodeStatus{
			Capacity: corev1.ResourceList{
				corev1.ResourceCPU:    *resource.NewQuantity(int64(targetVcpus), resource.DecimalSI),
				corev1.ResourceMemory: *resource.NewQuantity(int64(targetRam)*1024*1024, resource.BinarySI),
				corev1.ResourcePods:   *resource.NewQuantity(110, resource.DecimalSI),
			},
			Allocatable: corev1.ResourceList{
				corev1.ResourceCPU:    *resource.NewMilliQuantity(cpuAllocatableValue, resource.DecimalSI),
				corev1.ResourceMemory: *resource.NewQuantity(int64(allocatableRam)*1024*1024, resource.BinarySI),
				corev1.ResourcePods:   *resource.NewQuantity(110, resource.DecimalSI),
			},
		},
	}

	nodeBytes, err := node.Marshal()
	if err != nil {
		return nil, err
	}

	return &pb.NodeGroupTemplateNodeInfoResponse{NodeBytes: nodeBytes}, nil
}

func (s *externalGrpcServer) NodeGroupGetOptions(ctx context.Context, req *pb.NodeGroupAutoscalingOptionsRequest) (*pb.NodeGroupAutoscalingOptionsResponse, error) {
	klog.Infof("NodeGroupGetOptions called for group %s", req.Id)
	return &pb.NodeGroupAutoscalingOptionsResponse{
		NodeGroupAutoscalingOptions: &pb.NodeGroupAutoscalingOptions{
			ScaleDownUtilizationThreshold:    0.7,
			ScaleDownGpuUtilizationThreshold: 0.5,
			ZeroOrMaxNodeScaling:             false,
			IgnoreDaemonSetsUtilization:      false,
			ScaleDownUnneededDuration:        &durationpb.Duration{Seconds: 300},
			ScaleDownUnreadyDuration:         &durationpb.Duration{Seconds: 1200},
			MaxNodeProvisionDuration:         &durationpb.Duration{Seconds: 1200},
		},
	}, nil
}
