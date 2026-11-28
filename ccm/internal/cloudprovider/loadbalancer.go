package cloudprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	types "k8s.io/apimachinery/pkg/types"
	cloudprovider "k8s.io/cloud-provider"
	"k8s.io/klog/v2"
)

const (
	// Annotation keys for load balancer configuration
	annotationLoadBalancerID = "clo.ru/loadbalancer-id"

	// Default health monitor settings
	defaultHealthCheckDelay      = 80
	defaultHealthCheckTimeout    = 30
	defaultHealthCheckMaxRetries = 3
	defaultHealthCheckType       = cloapi.LoadBalancerCreateJSONBodyHealthmonitorTypeTCP
)

func (m *cloCloud) LoadBalancer() (cloudprovider.LoadBalancer, bool) {
	return &loadBalancerService{
		cloud:          m,
		addressManager: m.addressManager,
	}, true
}

type loadBalancerService struct {
	cloud          *cloCloud
	addressManager AddressManager
}

// GetLoadBalancer returns whether the specified load balancer exists, and if so, what its status is.
func (lb *loadBalancerService) GetLoadBalancer(ctx context.Context, clusterName string, service *v1.Service) (*v1.LoadBalancerStatus, bool, error) {
	lbID := lb.getLoadBalancerID(service)
	if lbID == "" {
		// Fallback to name search if ID is missing from annotations
		lbName := lb.GetLoadBalancerName(ctx, clusterName, service)
		existing, err := lb.findLoadBalancerByName(ctx, lbName)
		if err != nil {
			return nil, false, fmt.Errorf("failed to find load balancer by name: %w", err)
		}
		if existing == nil {
			return nil, false, nil
		}
		lbID = existing.Id
		lb.setLoadBalancerIDAnnotation(ctx, service, lbID)
	}

	resp, err := lb.cloud.client.LoadBalancerDetailWithResponse(ctx, lbID)
	if err != nil {
		if cloapi.IsNotFound(err) {
			return nil, false, nil
		}
		klog.Errorf("Failed to get load balancer %s: %v", lbID, err)
		return nil, false, nil
	}
	if resp.Error != nil {
		if resp.StatusCode() == 404 {
			return nil, false, nil
		}
		klog.Errorf("Failed to get load balancer %s: %s", lbID, resp.Error.Message)
		return nil, false, nil
	}
	if resp.OK == nil || resp.OK.Result == nil {
		klog.Errorf("Failed to get load balancer %s, status: %d", lbID, resp.StatusCode())
		return nil, false, nil
	}

	status, err := lb.buildLoadBalancerStatus(ctx, resp.OK.Result)
	if err != nil {
		klog.Errorf("Failed to build load balancer status for %s: %v", lbID, err)
		return nil, false, err
	}
	return status, true, nil
}

// GetLoadBalancerName returns the name of the load balancer.
func (lb *loadBalancerService) GetLoadBalancerName(ctx context.Context, clusterName string, service *v1.Service) string {
	return fmt.Sprintf("%s-%s-%s", clusterName, service.Namespace, service.Name)
}

// EnsureLoadBalancer creates a new load balancer or updates the existing one.
func (lb *loadBalancerService) EnsureLoadBalancer(ctx context.Context, clusterName string, service *v1.Service, nodes []*v1.Node) (*v1.LoadBalancerStatus, error) {
	lbName := lb.GetLoadBalancerName(ctx, clusterName, service)
	lbID := lb.getLoadBalancerID(service)

	// If ID is not in annotation, try to find by name to avoid duplicates
	if lbID == "" {
		existing, err := lb.findLoadBalancerByName(ctx, lbName)
		if err != nil {
			return nil, fmt.Errorf("failed to check for existing load balancer: %w", err)
		}
		if existing != nil {
			lbID = existing.Id
			klog.Infof("Found existing load balancer by name: %s, ID: %s", lbName, lbID)
			lb.setLoadBalancerIDAnnotation(ctx, service, lbID)
		}
	}

	// Resolve Address ID
	addressID, err := lb.addressManager.EnsureAddress(ctx, lb.cloud.projectID)
	if err != nil {
		if errors.Is(err, ErrAddressCreating) {
			klog.Infof("Waiting for external address creation for service %s", service.Name)
			return nil, err
		}
		return nil, fmt.Errorf("failed to ensure external address: %w", err)
	}

	// Check if load balancer already exists
	if lbID != "" {
		klog.Infof("Load balancer %s already exists, updating", lbID)
		err := lb.UpdateLoadBalancerWithID(ctx, lbID, clusterName, service, nodes)
		if err != nil {
			return nil, err
		}

		status, exists, err := lb.GetLoadBalancer(ctx, clusterName, service)
		if err != nil || !exists {
			return nil, fmt.Errorf("failed to get load balancer after update: %v", err)
		}
		return status, nil
	}

	// Create new load balancer
	klog.Infof("Creating new load balancer: %s, with address %s", lbName, addressID)

	nodeAddrIDs, err := lb.resolveNodeAddressIDs(ctx, nodes)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve node addresses: %w", err)
	}

	rules, err := lb.buildLoadBalancerRules(service, nodeAddrIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to build load balancer rules: %w", err)
	}

	algorithm := cloapi.LoadBalancerCreateJSONBodyAlgorithmROUNDROBIN

	body := cloapi.LoadBalancerCreateJSONBody{
		Name:      lbName,
		Algorithm: &algorithm,
		Address: &struct {
			DdosProtection *bool   `json:"ddos_protection,omitempty"`
			Id             *string `json:"id,omitempty"`
		}{
			Id: &addressID,
		},
		Healthmonitor: struct {
			Delay         int                                                       `json:"delay"`
			ExpectedCodes *string                                                   `json:"expected_codes,omitempty"`
			HttpMethod    *cloapi.LoadBalancerCreateJSONBodyHealthmonitorHttpMethod `json:"http_method,omitempty"`
			MaxRetries    int                                                       `json:"max_retries"`
			Timeout       int                                                       `json:"timeout"`
			Type          cloapi.LoadBalancerCreateJSONBodyHealthmonitorType        `json:"type"`
			UrlPath       *string                                                   `json:"url_path,omitempty"`
		}{
			Delay:      defaultHealthCheckDelay,
			Timeout:    defaultHealthCheckTimeout,
			MaxRetries: defaultHealthCheckMaxRetries,
			Type:       defaultHealthCheckType,
		},
		Rules: &rules,
	}

	createResp, err := lb.cloud.client.LoadBalancerCreateWithResponse(ctx, lb.cloud.projectID, cloapi.LoadBalancerCreateJSONRequestBody(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create load balancer: %w", err)
	}
	if createResp.Error != nil {
		return nil, fmt.Errorf("failed to create load balancer: %s (%s)", createResp.Error.Message, createResp.Error.Description)
	}
	if createResp.OK == nil || createResp.OK.Result == nil {
		return nil, fmt.Errorf("failed to create load balancer, status: %d", createResp.StatusCode())
	}

	lbResultID := createResp.OK.Result.Id
	klog.Infof("Load balancer created with ID: %s", lbResultID)
	lb.setLoadBalancerIDAnnotation(ctx, service, lbResultID)

	// Get the created load balancer details
	detailResp, err := lb.cloud.client.LoadBalancerDetailWithResponse(ctx, lbResultID)
	if err != nil {
		return nil, fmt.Errorf("failed to get load balancer details: %w", err)
	}
	if detailResp.Error != nil {
		return nil, fmt.Errorf("failed to get load balancer details: %s", detailResp.Error.Message)
	}
	if detailResp.OK == nil || detailResp.OK.Result == nil {
		return nil, fmt.Errorf("failed to get load balancer details, status: %d", detailResp.StatusCode())
	}

	return lb.buildLoadBalancerStatus(ctx, detailResp.OK.Result)
}

// UpdateLoadBalancer updates hosts under the specified load balancer.
func (lb *loadBalancerService) UpdateLoadBalancer(ctx context.Context, clusterName string, service *v1.Service, nodes []*v1.Node) error {
	lbID := lb.getLoadBalancerID(service)
	if lbID == "" {
		// Fallback to name search if ID is missing from annotations
		lbName := lb.GetLoadBalancerName(ctx, clusterName, service)
		existing, err := lb.findLoadBalancerByName(ctx, lbName)
		if err != nil {
			return fmt.Errorf("failed to find load balancer by name: %w", err)
		}
		if existing == nil {
			return fmt.Errorf("load balancer not found")
		}
		lbID = existing.Id
	}

	return lb.UpdateLoadBalancerWithID(ctx, lbID, clusterName, service, nodes)
}

func (lb *loadBalancerService) UpdateLoadBalancerWithID(ctx context.Context, lbID, clusterName string, service *v1.Service, nodes []*v1.Node) error {
	// 1. Get existing rules
	rulesResp, err := lb.cloud.client.RuleListWithResponse(ctx, lbID)
	if err != nil {
		return fmt.Errorf("failed to list LB rules: %w", err)
	}
	if rulesResp.Error != nil {
		return fmt.Errorf("failed to list LB rules: %s", rulesResp.Error.Message)
	}
	if rulesResp.OK == nil || rulesResp.OK.Result == nil {
		return fmt.Errorf("failed to list LB rules, status: %d", rulesResp.StatusCode())
	}

	existingRules := *rulesResp.OK.Result

	// 2. Build desired rules
	nodeAddrIDs, err := lb.resolveNodeAddressIDs(ctx, nodes)
	if err != nil {
		return fmt.Errorf("failed to resolve node addresses: %w", err)
	}

	desiredRules, err := lb.buildLoadBalancerRules(service, nodeAddrIDs)
	if err != nil {
		return fmt.Errorf("failed to build desired rules: %w", err)
	}

	// 3. Diff and Sync
	// Map desired rules for quick lookup
	// Key: "AddressID:ExtPort:IntPort"
	desiredMap := make(map[string]bool)
	for _, rule := range desiredRules {
		key := fmt.Sprintf("%s:%d:%d", rule.AddressId, rule.ExternalProtocolPort, rule.InternalProtocolPort)
		desiredMap[key] = true
	}

	// Find rules to delete (in existing but not in desired)
	for _, rule := range existingRules {
		key := fmt.Sprintf("%s:%d:%d", rule.Address, rule.ExternalProtocolPort, rule.InternalProtocolPort)

		if !desiredMap[key] {
			klog.V(2).Infof("Deleting obsolete rule %s", rule.Id)
			delResp, err := lb.cloud.client.RuleDeleteWithResponse(ctx, rule.Id)
			if err != nil {
				klog.Errorf("Failed to delete rule %s: %v", rule.Id, err)
				return fmt.Errorf("failed to delete rule %s: %w", rule.Id, err)
			}
			if delResp.Error != nil {
				klog.Errorf("Failed to delete rule %s: %s", rule.Id, delResp.Error.Message)
				return fmt.Errorf("failed to delete rule %s: %s", rule.Id, delResp.Error.Message)
			}
		}
	}

	// Find rules to create (in desired but not in existing)
	existingMap := make(map[string]bool)
	for _, rule := range existingRules {
		key := fmt.Sprintf("%s:%d:%d", rule.Address, rule.ExternalProtocolPort, rule.InternalProtocolPort)
		existingMap[key] = true
	}

	for _, rule := range desiredRules {
		key := fmt.Sprintf("%s:%d:%d", rule.AddressId, rule.ExternalProtocolPort, rule.InternalProtocolPort)
		if !existingMap[key] {
			klog.V(2).Infof("Creating new rule for %s", key)

			body := cloapi.RuleCreateJSONBody{
				AddressId:            rule.AddressId,
				ExternalProtocolPort: rule.ExternalProtocolPort,
				InternalProtocolPort: rule.InternalProtocolPort,
			}

			ruleResp, err := lb.cloud.client.RuleCreateWithResponse(ctx, lbID, cloapi.RuleCreateJSONRequestBody(body))
			if err != nil {
				return fmt.Errorf("failed to create rule: %w", err)
			}
			if ruleResp.Error != nil {
				return fmt.Errorf("failed to create rule: %s", ruleResp.Error.Message)
			}
		}
	}

	return nil
}

// EnsureLoadBalancerDeleted deletes the specified load balancer if it exists.
func (lb *loadBalancerService) EnsureLoadBalancerDeleted(ctx context.Context, clusterName string, service *v1.Service) error {
	lbID := lb.getLoadBalancerID(service)
	if lbID == "" {
		// Fallback to name search if ID is missing from annotations
		lbName := lb.GetLoadBalancerName(ctx, clusterName, service)
		existing, err := lb.findLoadBalancerByName(ctx, lbName)
		if err != nil {
			return fmt.Errorf("failed to check for existing load balancer: %w", err)
		}
		if existing != nil {
			lbID = existing.Id
			klog.Infof("Found existing load balancer by name: %s, ID: %s", lbName, lbID)
			lb.setLoadBalancerIDAnnotation(ctx, service, lbID)
		}
	}

	if lbID == "" {
		klog.V(2).Info("Load balancer ID not found, nothing to delete")
		return nil
	}

	klog.Infof("Deleting load balancer: %s", lbID)

	resp, err := lb.cloud.client.LoadBalancerDeleteWithResponse(ctx, lbID)
	if err != nil {
		if cloapi.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("failed to delete load balancer: %w", err)
	}
	if resp.Error != nil {
		if resp.StatusCode() == 404 {
			return nil
		}
		return fmt.Errorf("failed to delete load balancer: %s", resp.Error.Message)
	}
	if resp.StatusCode() != 200 && resp.StatusCode() != 204 {
		return fmt.Errorf("failed to delete load balancer, status: %d", resp.StatusCode())
	}

	klog.Infof("Load balancer %s deleted successfully", lbID)
	return nil
}

// Helper functions

func (lb *loadBalancerService) findLoadBalancerByName(ctx context.Context, name string) (*cloapi.LBDetailResponseSchema, error) {
	resp, err := lb.cloud.client.LoadBalancerListWithResponse(ctx, lb.cloud.projectID)
	if err != nil {
		return nil, err
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("failed to list load balancers: %s", resp.Error.Message)
	}
	if resp.OK == nil || resp.OK.Result == nil {
		return nil, fmt.Errorf("failed to list load balancers, status: %d", resp.StatusCode())
	}

	for _, balancer := range *resp.OK.Result {
		if balancer.Name == name {
			// Return a pointer to the balancer in the slice?
			// Range variable `balancer` is a copy. We should return a copy or pointer to element.
			// Since we just need ID, copy is fine.
			// But LBDetailResponseSchema might be large.
			b := balancer
			return &b, nil
		}
	}
	return nil, nil
}

func (lb *loadBalancerService) getLoadBalancerID(service *v1.Service) string {
	if service.Annotations == nil {
		return ""
	}
	return service.Annotations[annotationLoadBalancerID]
}

// setLoadBalancerIDAnnotation persists the CLO load balancer UUID on the Service
// so subsequent reconciles and deletions do not rely solely on name matching.
func (lb *loadBalancerService) setLoadBalancerIDAnnotation(ctx context.Context, service *v1.Service, lbID string) {
	if service == nil || lbID == "" {
		return
	}
	if service.Annotations == nil {
		service.Annotations = make(map[string]string)
	}
	if service.Annotations[annotationLoadBalancerID] == lbID {
		return
	}
	service.Annotations[annotationLoadBalancerID] = lbID

	if lb.cloud == nil || lb.cloud.kubeClient == nil {
		return
	}

	patchBytes, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				annotationLoadBalancerID: lbID,
			},
		},
	})
	if err != nil {
		klog.Warningf("Failed to marshal load balancer ID annotation patch for service %s/%s: %v", service.Namespace, service.Name, err)
		return
	}

	if _, err := lb.cloud.kubeClient.CoreV1().Services(service.Namespace).Patch(
		ctx,
		service.Name,
		types.MergePatchType,
		patchBytes,
		metav1.PatchOptions{},
	); err != nil {
		klog.Warningf("Failed to patch %s=%s on service %s/%s: %v", annotationLoadBalancerID, lbID, service.Namespace, service.Name, err)
	}
}

func (lb *loadBalancerService) buildLoadBalancerStatus(ctx context.Context, balancer *cloapi.LBDetailResponseSchema) (*v1.LoadBalancerStatus, error) {
	ingress := []v1.LoadBalancerIngress{}
	if len(balancer.Addresses) > 0 {
		// Fetch all addresses in the project once to avoid sequential API calls
		allAddresses, err := lb.addressManager.ListAddresses(ctx, lb.cloud.projectID)
		if err != nil {
			return nil, fmt.Errorf("failed to list project addresses: %w", err)
		}

		addressMap := make(map[string]string)
		for _, addr := range allAddresses {
			if addr.Address != nil {
				addressMap[addr.Id] = *addr.Address
			}
		}

		for _, addrID := range balancer.Addresses {
			if ip, ok := addressMap[addrID]; ok {
				ingress = append(ingress, v1.LoadBalancerIngress{
					IP: ip,
				})
			} else {
				klog.Warningf("Address %s not found in project for LB %s", addrID, balancer.Id)
			}
		}
	}
	return &v1.LoadBalancerStatus{
		Ingress: ingress,
	}, nil
}

func (lb *loadBalancerService) buildLoadBalancerRules(service *v1.Service, nodeAddressIDs []string) ([]struct {
	AddressId            string `json:"address_id"`
	ExternalProtocolPort int    `json:"external_protocol_port"`
	InternalProtocolPort int    `json:"internal_protocol_port"`
}, error) {
	rules := []struct {
		AddressId            string `json:"address_id"`
		ExternalProtocolPort int    `json:"external_protocol_port"`
		InternalProtocolPort int    `json:"internal_protocol_port"`
	}{}

	for _, port := range service.Spec.Ports {
		for _, nodeAddrID := range nodeAddressIDs {
			rules = append(rules, struct {
				AddressId            string `json:"address_id"`
				ExternalProtocolPort int    `json:"external_protocol_port"`
				InternalProtocolPort int    `json:"internal_protocol_port"`
			}{
				AddressId:            nodeAddrID,
				ExternalProtocolPort: int(port.Port),
				InternalProtocolPort: int(port.NodePort),
			})
		}
	}

	if len(rules) == 0 {
		return nil, fmt.Errorf("no valid rules could be created")
	}

	return rules, nil
}

func (lb *loadBalancerService) resolveNodeAddressIDs(ctx context.Context, nodes []*v1.Node) ([]string, error) {
	if len(nodes) == 0 {
		return nil, fmt.Errorf("no available nodes for LoadBalancer")
	}

	// 1. Fetch all servers in project once
	serversResp, err := lb.cloud.client.ProjectServerListWithResponse(ctx, lb.cloud.projectID)
	if err != nil {
		return nil, fmt.Errorf("failed to list servers: %w", err)
	}
	if serversResp.Error != nil {
		return nil, fmt.Errorf("failed to list servers: %s", serversResp.Error.Message)
	}
	if serversResp.OK == nil || serversResp.OK.Result == nil {
		return nil, fmt.Errorf("failed to list servers, status: %d", serversResp.StatusCode())
	}

	serverMap := make(map[string]cloapi.ServerSchema)
	for _, srv := range *serversResp.OK.Result {
		serverMap[srv.Id] = srv
	}

	// 2. Fetch all addresses in project once
	addressesResp, err := lb.cloud.client.ProjectAddressesListWithResponse(ctx, lb.cloud.projectID)
	if err != nil {
		return nil, fmt.Errorf("failed to list addresses: %w", err)
	}
	if addressesResp.Error != nil {
		return nil, fmt.Errorf("failed to list addresses: %s", addressesResp.Error.Message)
	}
	if addressesResp.OK == nil || addressesResp.OK.Result == nil {
		return nil, fmt.Errorf("failed to list addresses, status: %d", addressesResp.StatusCode())
	}

	addressMap := make(map[string]cloapi.AddressSchema)
	for _, addr := range *addressesResp.OK.Result {
		addressMap[addr.Id] = addr
	}

	// 3. Resolve addresses for each node
	inst := &instancesV2{cloud: lb.cloud}
	var ids []string
	for _, node := range nodes {
		if node.Spec.ProviderID != "" && !strings.HasPrefix(node.Spec.ProviderID, CloProviderIDPrefix) {
			klog.V(4).Infof("Skipping load balancer node %s: not a CLO node", node.Name)
			continue
		}

		serverID, err := inst.getServerIDFromNode(node)
		if err != nil {
			klog.Warningf("Failed to get server ID for node %s: %v", node.Name, err)
			continue
		}

		server, ok := serverMap[serverID]
		if !ok {
			klog.Warningf("Server %s not found in pre-fetched list", serverID)
			continue
		}

		if server.Addresses == nil {
			klog.Warningf("Server %s has no addresses", serverID)
			continue
		}

		found := false
		for _, addrID := range *server.Addresses {
			addr, ok := addressMap[addrID]
			if !ok {
				continue
			}
			// Use first non-external (internal) address
			if !addr.External {
				ids = append(ids, addrID)
				found = true
				break
			}
		}
		if !found {
			klog.Warningf("No internal address found for node %s (server %s)", node.Name, serverID)
		}
	}

	if len(ids) == 0 {
		return nil, fmt.Errorf("no available nodes for LoadBalancer")
	}
	return ids, nil
}
