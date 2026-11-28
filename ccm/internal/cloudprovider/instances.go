package cloudprovider

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	v1 "k8s.io/api/core/v1"
	cloudprovider "k8s.io/cloud-provider"
	"k8s.io/klog/v2"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
)

var ErrServerNotFound = errors.New("server not found")

func (m *cloCloud) InstancesV2() (cloudprovider.InstancesV2, bool) {
	return &instancesV2{
		cloud: m,
	}, true
}

type instancesV2 struct {
	cloud *cloCloud
}

// getInstanceInternalAddressID returns the UUID of the node's internal IP address.
func (i *instancesV2) getInstanceInternalAddressID(ctx context.Context, node *v1.Node) (string, error) {
	serverID, err := i.getServerIDFromNode(node)
	if err != nil {
		return "", err
	}

	resp, err := i.getProjectAddresses(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to list addresses for %s: %w", serverID, err)
	}
	if resp.Error != nil {
		return "", fmt.Errorf("failed to list addresses for %s: %s", serverID, resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return "", fmt.Errorf("failed to list addresses for %s, status: %d", serverID, resp.StatusCode())
	}

	for _, addr := range *resp.OK.Result {
		if addr.AttachedTo != nil &&
			addr.AttachedTo.Entity == "server" &&
			addr.AttachedTo.Id == serverID &&
			!addr.External {
			return addr.Id, nil
		}
	}

	return "", fmt.Errorf("no internal address found for server %s", serverID)
}

const (
	// TaintExternalCloudProvider is a taint applied by the kubelet when it is running with the external cloud provider.
	// The CCM is responsible for removing this taint after it has initialized the node.
	TaintExternalCloudProvider = "node.cloudprovider.kubernetes.io/uninitialized"
	// CloProviderIDPrefix is the prefix for CLO provider IDs.
	CloProviderIDPrefix = ProviderName + "://"

	// LabelNodeHostType is the label for the hosting provider type.
	LabelNodeHostType = "hosting.provider.com/type"
	// LabelNodeProjectID is the label for the project ID.
	LabelNodeProjectID = "hosting.provider.com/project"
)

// InstanceExists returns true if the instance for the given node exists according to the cloud provider.
func (i *instancesV2) InstanceExists(ctx context.Context, node *v1.Node) (bool, error) {
	if node.Spec.ProviderID != "" {
		if !strings.HasPrefix(node.Spec.ProviderID, CloProviderIDPrefix) {
			klog.V(4).Infof("Skipping InstanceExists check for foreign node %s (ProviderID: %s)", node.Name, node.Spec.ProviderID)
			return true, nil
		}
	} else {
		// If no ProviderID, check if it has the uninitialized taint.
		// If it DOES NOT have the taint, it's a vanilla node or already initialized node that we should not delete.
		hasUninitializedTaint := false
		for _, taint := range node.Spec.Taints {
			if taint.Key == TaintExternalCloudProvider {
				hasUninitializedTaint = true
				break
			}
		}
		if !hasUninitializedTaint {
			klog.V(4).Infof("Skipping InstanceExists check for node %s: no providerID and no uninitialized taint", node.Name)
			return true, nil
		}
	}

	i.cloud.existsCacheLock.RLock()
	if entry, ok := i.cloud.existsCache[node.Name]; ok {
		if time.Since(entry.timestamp) < 30*time.Second {
			i.cloud.existsCacheLock.RUnlock()
			return entry.exists, nil
		}
	}
	i.cloud.existsCacheLock.RUnlock()

	serverID, err := i.getServerIDFromNode(node)
	if err != nil {
		if errors.Is(err, ErrServerNotFound) {
			// Do not cache negative results
			return false, nil
		}
		return false, err
	}

	resp, err := i.cloud.client.ServerDetailWithResponse(ctx, serverID)
	if err != nil {
		if cloapi.IsNotFound(err) {
			return false, nil
		}
		// Network or other API error
		return false, err
	}
	if resp.Error != nil {
		if resp.StatusCode() == 404 {
			return false, nil
		}
		return false, fmt.Errorf("failed to get server details: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return false, fmt.Errorf("failed to get server details, status: %d", resp.StatusCode())
	}

	i.updateExistsCache(node.Name, true)
	return true, nil
}

func (i *instancesV2) updateExistsCache(nodeName string, exists bool) {
	i.cloud.existsCacheLock.Lock()
	defer i.cloud.existsCacheLock.Unlock()
	i.cloud.existsCache[nodeName] = existsCacheEntry{
		exists:    exists,
		timestamp: time.Now(),
	}
}

// InstanceShutdown returns true if the instance is shutdown according to the cloud provider.
func (i *instancesV2) InstanceShutdown(ctx context.Context, node *v1.Node) (bool, error) {
	if node.Spec.ProviderID != "" && !strings.HasPrefix(node.Spec.ProviderID, CloProviderIDPrefix) {
		klog.V(4).Infof("Skipping InstanceShutdown check for foreign node %s (ProviderID: %s)", node.Name, node.Spec.ProviderID)
		return false, nil
	}

	serverID, err := i.getServerIDFromNode(node)
	if err != nil {
		return false, err
	}

	resp, err := i.cloud.client.ServerDetailWithResponse(ctx, serverID)
	if err != nil {
		return false, err
	}
	if resp.Error != nil {
		return false, fmt.Errorf("failed to get server details: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return false, fmt.Errorf("failed to get server details, status: %d", resp.StatusCode())
	}

	server := resp.OK.Result
	// Check if server is in stopped/shutdown state
	return server.Status == "STOPPED" ||
		server.Status == "STOPPING" ||
		server.Status == "ERROR" ||
		server.Status == "BLOCKED", nil
}

// InstanceMetadata returns the instance's metadata.
func (i *instancesV2) InstanceMetadata(ctx context.Context, node *v1.Node) (*cloudprovider.InstanceMetadata, error) {
	if node.Spec.ProviderID != "" && !strings.HasPrefix(node.Spec.ProviderID, CloProviderIDPrefix) {
		klog.V(4).Infof("Skipping InstanceMetadata for foreign node %s (ProviderID: %s)", node.Name, node.Spec.ProviderID)
		return nil, fmt.Errorf("node %s is not a CLO node", node.Name)
	}

	i.cloud.metadataCacheLock.RLock()
	if entry, ok := i.cloud.metadataCache[node.Name]; ok {
		if time.Since(entry.timestamp) < 3*time.Minute {
			i.cloud.metadataCacheLock.RUnlock()
			return entry.metadata, nil
		}
	}
	i.cloud.metadataCacheLock.RUnlock()

	serverID, err := i.getServerIDFromNode(node)
	if err != nil {
		return nil, err
	}

	resp, err := i.cloud.client.ServerDetailWithResponse(ctx, serverID)
	if err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("failed to get server details: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, fmt.Errorf("failed to get server details, status: %d", resp.StatusCode())
	}

	server := resp.OK.Result

	if server.Datacenter == "" {
		return nil, fmt.Errorf("server datacenter is empty for server %s", server.Id)
	}

	// 1. Fetch all project addresses to avoid N+1 requests (using cache)
	addrResp, err := i.getProjectAddresses(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list addresses for metadata: %w", err)
	}
	if addrResp.Error != nil {
		return nil, fmt.Errorf("failed to list addresses for metadata: %s", addrResp.Error.Message)
	}
	if addrResp.OK == nil || addrResp.OK.Result == nil {
		return nil, fmt.Errorf("failed to list addresses for metadata, status: %d", addrResp.StatusCode())
	}

	nodeAddresses := []v1.NodeAddress{}
	for _, addr := range *addrResp.OK.Result {
		if addr.AttachedTo != nil &&
			addr.AttachedTo.Entity == "server" &&
			addr.AttachedTo.Id == serverID {
			if addr.Address == nil {
				continue
			}
			addrType := v1.NodeInternalIP
			if addr.External {
				addrType = v1.NodeExternalIP
			}
			nodeAddresses = append(nodeAddresses, v1.NodeAddress{
				Type:    addrType,
				Address: *addr.Address,
			})
		}
	}

	// Build instance type from flavor
	if server.Flavor == nil {
		return nil, fmt.Errorf("server flavor is nil for server %s", server.Id)
	}
	instanceType := fmt.Sprintf("vcpus-%d-ram-%d", server.Flavor.Vcpus, server.Flavor.Ram)

	// Normalize region: lowercase, remove spaces, and sanitize
	// Allowed characters in K8s labels: [a-z0-9A-Z] (start/end) and [-_.a-z0-9A-Z] inside
	// We convert to lower, so [a-z0-9-.]
	region := strings.ToLower(strings.ReplaceAll(server.Datacenter, " ", ""))

	// Remove any invalid characters
	reg := regexp.MustCompile("[^a-z0-9-.]")
	region = reg.ReplaceAllString(region, "")

	// Ensure it starts/ends with alphanumeric (strip leading/trailing non-alphanumeric if needed)
	// But usually Datacenter names are simple. Just in case:
	region = strings.Trim(region, "-.")

	meta := &cloudprovider.InstanceMetadata{
		ProviderID:    fmt.Sprintf("%s://%s", ProviderName, server.Id),
		InstanceType:  instanceType,
		NodeAddresses: nodeAddresses,
		Zone:          "",
		Region:        region,
	}

	i.updateMetadataCache(node.Name, meta)
	return meta, nil
}

func (i *instancesV2) updateMetadataCache(nodeName string, meta *cloudprovider.InstanceMetadata) {
	i.cloud.metadataCacheLock.Lock()
	defer i.cloud.metadataCacheLock.Unlock()
	i.cloud.metadataCache[nodeName] = metadataCacheEntry{
		metadata:  meta,
		timestamp: time.Now(),
	}
}

// InitializeNode adds custom CLO labels to the node object.
func (i *instancesV2) InitializeNode(ctx context.Context, node *v1.Node) error {
	if node.Labels == nil {
		node.Labels = make(map[string]string)
	}
	node.Labels[LabelNodeHostType] = "clo"
	node.Labels[LabelNodeProjectID] = i.cloud.projectID
	return nil
}

// getProjectAddresses returns cached project addresses or fetches them
func (i *instancesV2) getProjectAddresses(ctx context.Context) (*cloapi.ProjectAddressesListResponse, error) {
	i.cloud.addressCacheLock.RLock()
	if i.cloud.addressCache != nil && time.Since(i.cloud.addressCacheTime) < 10*time.Second {
		defer i.cloud.addressCacheLock.RUnlock()
		return i.cloud.addressCache, nil
	}
	i.cloud.addressCacheLock.RUnlock()

	i.cloud.addressCacheLock.Lock()
	defer i.cloud.addressCacheLock.Unlock()

	// Double check locking
	if i.cloud.addressCache != nil && time.Since(i.cloud.addressCacheTime) < 10*time.Second {
		return i.cloud.addressCache, nil
	}

	resp, err := i.cloud.client.ProjectAddressesListWithResponse(ctx, i.cloud.projectID)
	if err != nil {
		return nil, err
	}

	// Only cache successful responses
	if resp.OK != nil {
		i.cloud.addressCache = resp
		i.cloud.addressCacheTime = time.Now()
	}

	return resp, nil
}

// getServerIDFromNode extracts server ID from node's providerID or name
func (i *instancesV2) getServerIDFromNode(node *v1.Node) (string, error) {
	// First try to get from providerID
	if node.Spec.ProviderID != "" {
		// Expected format: clo://<server-id>
		providerID := node.Spec.ProviderID
		if strings.HasPrefix(providerID, CloProviderIDPrefix) {
			return providerID[len(CloProviderIDPrefix):], nil
		}
	}

	// Fallback to node name - need to find server UUID by name
	if node.Name != "" {
		klog.Infof("Looking up server UUID by name: %s", node.Name)
		return i.getServerUUIDByName(context.Background(), node.Name)
	}

	return "", fmt.Errorf("unable to determine server ID from node")
}

// getServerUUIDByName finds server UUID by its name
func (i *instancesV2) getServerUUIDByName(ctx context.Context, serverName string) (string, error) {
	resp, err := i.cloud.client.ProjectServerListWithResponse(ctx, i.cloud.projectID)
	if err != nil {
		return "", fmt.Errorf("failed to list servers: %w", err)
	}
	if resp.Error != nil {
		return "", fmt.Errorf("failed to list servers: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return "", fmt.Errorf("failed to list servers, status: %d", resp.StatusCode())
	}

	for _, server := range *resp.OK.Result {
		if strings.EqualFold(server.Name, serverName) {
			klog.Infof("Found server UUID %s for name %s", server.Id, serverName)
			return server.Id, nil
		}
	}

	return "", fmt.Errorf("server with name %s not found: %w", serverName, ErrServerNotFound)
}
