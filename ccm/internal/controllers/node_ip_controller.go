package controllers

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	cloudprovider "clo-k8s/ccm/internal/cloudprovider"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	listers "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"
)

const (
	AnnotationExternalIP = "clo.ru/external-ip"
	FinalizerExternalIP  = "clo.ru/external-ip-cleanup"
)

type NodeIPController struct {
	client         kubernetes.Interface
	nodeLister     listers.NodeLister
	nodesSynced    cache.InformerSynced
	addressManager cloudprovider.AddressManager
	projectID      string
	resyncPeriod   time.Duration
	queue          workqueue.TypedRateLimitingInterface[string]
}

// NewNodeIPController creates a new NodeIPController.
func NewNodeIPController(
	client kubernetes.Interface,
	informerFactory informers.SharedInformerFactory,
	addressManager cloudprovider.AddressManager,
	projectID string,
	resyncPeriod time.Duration,
) *NodeIPController {
	nodeInformer := informerFactory.Core().V1().Nodes()

	c := &NodeIPController{
		client:         client,
		nodeLister:     nodeInformer.Lister(),
		nodesSynced:    nodeInformer.Informer().HasSynced,
		addressManager: addressManager,
		projectID:      projectID,
		resyncPeriod:   resyncPeriod,
		queue: workqueue.NewTypedRateLimitingQueue(
			workqueue.DefaultTypedControllerRateLimiter[string](),
		),
	}

	if _, err := nodeInformer.Informer().AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			key, err := cache.MetaNamespaceKeyFunc(obj)
			if err == nil {
				c.queue.Add(key)
			}
		},
		UpdateFunc: func(old, new interface{}) {
			key, err := cache.MetaNamespaceKeyFunc(new)
			if err == nil {
				c.queue.Add(key)
			}
		},
	}); err != nil {
		klog.Errorf("Failed to add node event handler: %v", err)
	}

	return c
}

// Name returns the name of the controller.
func (c *NodeIPController) Name() string {
	return "clo-node-ip-controller"
}

// Run starts the controller's main loop.
func (c *NodeIPController) Run(ctx context.Context) {
	klog.Info("Starting NodeIPController")
	defer klog.Info("Shutting down NodeIPController")
	defer c.queue.ShutDown()

	if !cache.WaitForCacheSync(ctx.Done(), c.nodesSynced) {
		klog.Error("Timed out waiting for caches to sync")
		return
	}

	// Run worker for the queue
	go wait.UntilWithContext(ctx, c.runWorker, time.Second)

	// Still run periodic full resync
	go wait.UntilWithContext(ctx, c.reconcileAllNodes, c.resyncPeriod)

	<-ctx.Done()
}

func (c *NodeIPController) runWorker(ctx context.Context) {
	for c.processNextItem(ctx) {
	}
}

func (c *NodeIPController) processNextItem(ctx context.Context) bool {
	key, quit := c.queue.Get()
	if quit {
		return false
	}
	defer c.queue.Done(key)

	err := c.syncNode(ctx, key)
	c.handleErr(err, key)

	return true
}

func (c *NodeIPController) syncNode(ctx context.Context, key string) error {
	_, name, err := cache.SplitMetaNamespaceKey(key)
	if err != nil {
		return err
	}

	node, err := c.nodeLister.Get(name)
	if err != nil {
		return err
	}

	return c.reconcileNode(ctx, node)
}

func (c *NodeIPController) handleErr(err error, key string) {
	if err == nil {
		c.queue.Forget(key)
		return
	}

	if c.queue.NumRequeues(key) < 5 {
		klog.Infof("Error syncing node %v: %v. Retrying.", key, err)
		c.queue.AddRateLimited(key)
		return
	}

	c.queue.Forget(key)
	runtime.HandleError(err)
}

func (c *NodeIPController) reconcileAllNodes(ctx context.Context) {
	nodes, err := c.nodeLister.List(labels.Everything())
	if err != nil {
		klog.Errorf("Failed to list nodes: %v", err)
		return
	}

	for _, node := range nodes {
		c.queue.Add(node.Name)
	}
}

// reconcileNode ensures the node has an external IP address only if the required annotation is present.
// It skips control-plane and master nodes.
// If the annotation is missing, it ensures any attached external IP is released.
func (c *NodeIPController) reconcileNode(ctx context.Context, node *v1.Node) error {
	if node.Spec.ProviderID == "" || !strings.HasPrefix(node.Spec.ProviderID, "clo://") {
		return nil
	}

	// Skip control-plane nodes
	if _, ok := node.Labels["node-role.kubernetes.io/control-plane"]; ok {
		return nil
	}
	if _, ok := node.Labels["node-role.kubernetes.io/master"]; ok {
		return nil
	}

	serverID := strings.TrimPrefix(node.Spec.ProviderID, "clo://")
	wantIP := node.Annotations[AnnotationExternalIP] == "true"

	// Check if being deleted
	if !node.DeletionTimestamp.IsZero() {
		klog.Infof("Node %s is being deleted, releasing external IP", node.Name)
		if err := c.addressManager.ReleaseAddressFromNode(ctx, serverID, c.projectID); err != nil {
			return err
		}
		return c.removeFinalizer(ctx, node)
	}

	// Check if node already has an external IP in K8s status
	var hasExternalIP bool
	for _, addr := range node.Status.Addresses {
		if addr.Type == v1.NodeExternalIP {
			hasExternalIP = true
			break
		}
	}

	if wantIP {
		// Ensure finalizer
		if err := c.ensureFinalizer(ctx, node); err != nil {
			return err
		}

		if hasExternalIP {
			klog.V(4).Infof("Node %s already has external IP, skipping", node.Name)
			return nil
		}
		klog.Infof("Annotation %s=true detected for node %s, ensuring external IP", AnnotationExternalIP, node.Name)
		addrID, err := c.addressManager.EnsureAddressForNode(ctx, serverID, c.projectID)
		if err != nil {
			return err
		}
		if addrID != "" {
			addr, err := c.addressManager.GetAddress(ctx, addrID)
			if err != nil {
				return err
			}
			if addr != nil && addr.Address != nil && *addr.Address != "" {
				if err := c.addExternalIPToStatus(ctx, node, *addr.Address); err != nil {
					return err
				}
			}
		}
		return nil
	} else {
		// If annotation is not true, we should ensure NO managed external IP is attached.
		if hasExternalIP {
			klog.Infof("Unauthorized or managed external IP detected for node %s without annotation, releasing it", node.Name)
			if err := c.addressManager.ReleaseAddressFromNode(ctx, serverID, c.projectID); err != nil {
				return err
			}

			// Explicitly remove the ExternalIP from node status to ensure it disappears immediately
			if err := c.removeExternalIPFromStatus(ctx, node); err != nil {
				klog.Errorf("Failed to remove ExternalIP from node %s status: %v", node.Name, err)
			}
		}
		return c.removeFinalizer(ctx, node)
	}
}

func (c *NodeIPController) addExternalIPToStatus(ctx context.Context, node *v1.Node, ip string) error {
	for _, addr := range node.Status.Addresses {
		if addr.Type == v1.NodeExternalIP && addr.Address == ip {
			return nil
		}
	}

	newAddresses := append([]v1.NodeAddress{}, node.Status.Addresses...)
	newAddresses = append(newAddresses, v1.NodeAddress{
		Type:    v1.NodeExternalIP,
		Address: ip,
	})
	return c.patchStatusAddresses(ctx, node.Name, newAddresses)
}

func (c *NodeIPController) removeExternalIPFromStatus(ctx context.Context, node *v1.Node) error {
	newAddresses := []v1.NodeAddress{}
	found := false
	for _, addr := range node.Status.Addresses {
		if addr.Type == v1.NodeExternalIP {
			found = true
			continue
		}
		newAddresses = append(newAddresses, addr)
	}

	if !found {
		return nil
	}

	return c.patchStatusAddresses(ctx, node.Name, newAddresses)
}

func (c *NodeIPController) patchStatusAddresses(ctx context.Context, nodeName string, addresses []v1.NodeAddress) error {
	patchData := map[string]interface{}{
		"status": map[string]interface{}{
			"addresses": addresses,
		},
	}
	patchBytes, err := json.Marshal(patchData)
	if err != nil {
		return err
	}

	_, err = c.client.CoreV1().Nodes().Patch(ctx, nodeName, types.MergePatchType, patchBytes, metav1.PatchOptions{}, "status")
	return err
}

func (c *NodeIPController) ensureFinalizer(ctx context.Context, node *v1.Node) error {
	for _, f := range node.Finalizers {
		if f == FinalizerExternalIP {
			return nil
		}
	}

	klog.Infof("Adding finalizer %s to node %s", FinalizerExternalIP, node.Name)
	newFinalizers := append(node.Finalizers, FinalizerExternalIP)
	return c.patchFinalizers(ctx, node, newFinalizers)
}

func (c *NodeIPController) removeFinalizer(ctx context.Context, node *v1.Node) error {
	found := false
	newFinalizers := []string{}
	for _, f := range node.Finalizers {
		if f == FinalizerExternalIP {
			found = true
			continue
		}
		newFinalizers = append(newFinalizers, f)
	}

	if !found {
		return nil
	}

	klog.Infof("Removing finalizer %s from node %s", FinalizerExternalIP, node.Name)
	return c.patchFinalizers(ctx, node, newFinalizers)
}

func (c *NodeIPController) patchFinalizers(ctx context.Context, node *v1.Node, finalizers []string) error {
	patchData := map[string]interface{}{
		"metadata": map[string]interface{}{
			"finalizers": finalizers,
		},
	}
	patchBytes, err := json.Marshal(patchData)
	if err != nil {
		return err
	}

	_, err = c.client.CoreV1().Nodes().Patch(ctx, node.Name, types.MergePatchType, patchBytes, metav1.PatchOptions{})
	return err
}
