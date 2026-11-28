package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	listers "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
	cloudprovider "k8s.io/cloud-provider"
	"k8s.io/klog/v2"
)

type LabelReconciler struct {
	client       kubernetes.Interface
	nodeLister   listers.NodeLister
	nodesSynced  cache.InformerSynced
	cloud        cloudprovider.Interface
	resyncPeriod time.Duration
}

func NewLabelReconciler(
	client kubernetes.Interface,
	informerFactory informers.SharedInformerFactory,
	cloud cloudprovider.Interface,
	resyncPeriod time.Duration,
) *LabelReconciler {
	nodeInformer := informerFactory.Core().V1().Nodes()

	c := &LabelReconciler{
		client:       client,
		nodeLister:   nodeInformer.Lister(),
		nodesSynced:  nodeInformer.Informer().HasSynced,
		cloud:        cloud,
		resyncPeriod: resyncPeriod,
	}

	return c
}

func (c *LabelReconciler) Name() string {
	return "clo-label-reconciler"
}

func (c *LabelReconciler) Run(ctx context.Context) {
	klog.Info("Starting LabelReconciler")
	defer klog.Info("Shutting down LabelReconciler")

	if !cache.WaitForCacheSync(ctx.Done(), c.nodesSynced) {
		klog.Error("Timed out waiting for caches to sync")
		return
	}

	// Run reconciliation loop every resyncPeriod
	go wait.UntilWithContext(ctx, c.reconcileAllNodes, c.resyncPeriod)

	<-ctx.Done()
}

func (c *LabelReconciler) reconcileAllNodes(ctx context.Context) {
	nodes, err := c.nodeLister.List(labels.Everything())
	if err != nil {
		klog.Errorf("Failed to list nodes: %v", err)
		return
	}

	for _, node := range nodes {
		if err := c.reconcileNode(ctx, node); err != nil {
			klog.Errorf("Failed to reconcile labels for node %s: %v", node.Name, err)
		}
	}
}

func (c *LabelReconciler) reconcileNode(ctx context.Context, node *v1.Node) error {
	instances, ok := c.cloud.InstancesV2()
	if !ok {
		return fmt.Errorf("InstancesV2 not supported")
	}

	// Get metadata from cloud provider
	meta, err := instances.InstanceMetadata(ctx, node)
	if err != nil {
		return fmt.Errorf("failed to get instance metadata: %w", err)
	}

	desiredLabels := make(map[string]string)

	// Try to call InitializeNode if available to get additional labels
	type Initializer interface {
		InitializeNode(context.Context, *v1.Node) error
	}
	if init, ok := instances.(Initializer); ok {
		// We use a copy to avoid side effects during label gathering
		nodeCopy := node.DeepCopy()
		if err := init.InitializeNode(ctx, nodeCopy); err == nil {
			for k, v := range nodeCopy.Labels {
				desiredLabels[k] = v
			}
		}
	}

	// Metadata (region) has priority over what InitializeNode might have set
	if meta.Region != "" {
		desiredLabels[v1.LabelTopologyRegion] = meta.Region
	}

	labelsToUpdate := make(map[string]string)
	for k, v := range desiredLabels {
		if node.Labels[k] != v {
			labelsToUpdate[k] = v
		}
	}

	if len(labelsToUpdate) == 0 {
		return nil
	}

	klog.Infof("Updating labels for node %s: %v", node.Name, labelsToUpdate)

	// Patch node labels
	patchData := map[string]interface{}{
		"metadata": map[string]interface{}{
			"labels": labelsToUpdate,
		},
	}
	patchBytes, err := json.Marshal(patchData)
	if err != nil {
		return fmt.Errorf("failed to marshal patch: %w", err)
	}

	_, err = c.client.CoreV1().Nodes().Patch(ctx, node.Name, types.MergePatchType, patchBytes, metav1.PatchOptions{})
	if err != nil {
		return fmt.Errorf("failed to patch node labels: %w", err)
	}

	return nil
}
