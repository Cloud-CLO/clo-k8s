package main

import (
	cloprovider "clo-k8s/ccm/internal/cloudprovider"
	"clo-k8s/ccm/internal/controllers"
	"context"
	"os"
	"time"

	"k8s.io/apimachinery/pkg/util/wait"
	cloudprovider "k8s.io/cloud-provider"
	"k8s.io/cloud-provider/app"
	"k8s.io/cloud-provider/app/config"
	"k8s.io/cloud-provider/names"
	"k8s.io/cloud-provider/options"
	"k8s.io/component-base/cli"
	cliflag "k8s.io/component-base/cli/flag"
	_ "k8s.io/component-base/logs/json/register"          // register optional JSON log format
	_ "k8s.io/component-base/metrics/prometheus/clientgo" // load all the prometheus client-go plugins
	_ "k8s.io/component-base/metrics/prometheus/version"  // for version metric registration
	controllermanagerapp "k8s.io/controller-manager/app"
	"k8s.io/controller-manager/controller"
	"k8s.io/klog/v2"
)

func main() {
	ccmOptions, err := options.NewCloudControllerManagerOptions()
	if err != nil {
		klog.Fatalf("unable to initialize command options: %v", err)
	}

	fss := cliflag.NamedFlagSets{}
	command := app.NewCloudControllerManagerCommand(ccmOptions, cloudInitializer, controllerInitializers(), names.CCMControllerAliases(), fss, wait.NeverStop)
	code := cli.Run(command)
	os.Exit(code)
}

// If custom ClientNames are used, as below, then the controller will not use
// the API server bootstrapped RBAC, and instead will require it to be installed
// separately.
func controllerInitializers() map[string]app.ControllerInitFuncConstructor {
	controllerInitializers := app.DefaultInitFuncConstructors
	if constructor, ok := controllerInitializers[names.CloudNodeController]; ok {
		constructor.InitContext.ClientName = "clo-external-cloud-node-controller"
		controllerInitializers[names.CloudNodeController] = constructor
	}
	if constructor, ok := controllerInitializers[names.CloudNodeLifecycleController]; ok {
		constructor.InitContext.ClientName = "clo-external-cloud-node-lifecycle-controller"
		controllerInitializers[names.CloudNodeLifecycleController] = constructor
	}
	if constructor, ok := controllerInitializers[names.ServiceLBController]; ok {
		constructor.InitContext.ClientName = "clo-external-service-controller"
		controllerInitializers[names.ServiceLBController] = constructor
	}
	if constructor, ok := controllerInitializers[names.NodeRouteController]; ok {
		constructor.InitContext.ClientName = "clo-external-route-controller"
		controllerInitializers[names.NodeRouteController] = constructor
	}

	// Add custom LabelReconciler
	controllerInitializers["label-reconciler"] = app.ControllerInitFuncConstructor{
		InitContext: app.ControllerInitContext{
			ClientName: "clo-label-reconciler",
		},
		Constructor: func(initContext app.ControllerInitContext, config *config.CompletedConfig, cloud cloudprovider.Interface) app.InitFunc {
			return func(ctx context.Context, controllerContext controllermanagerapp.ControllerContext) (controller.Interface, bool, error) {
				reconciler := controllers.NewLabelReconciler(
					controllerContext.ClientBuilder.ClientOrDie("clo-label-reconciler"),
					controllerContext.InformerFactory,
					cloud,
					5*time.Minute, // Resync period
				)
				// Start the reconciler manually as the manager might not call Run()
				go reconciler.Run(ctx)
				return reconciler, true, nil
			}
		},
	}

	// Add custom NodeIPController
	controllerInitializers["node-ip-controller"] = app.ControllerInitFuncConstructor{
		InitContext: app.ControllerInitContext{
			ClientName: "clo-node-ip-controller",
		},
		Constructor: func(initContext app.ControllerInitContext, config *config.CompletedConfig, cloud cloudprovider.Interface) app.InitFunc {
			return func(ctx context.Context, controllerContext controllermanagerapp.ControllerContext) (controller.Interface, bool, error) {
				type CLOInterface interface {
					AddressManager() cloprovider.AddressManager
					ProjectID() string
				}
				clo, ok := cloud.(CLOInterface)
				if !ok {
					return nil, false, nil
				}

				c := controllers.NewNodeIPController(
					controllerContext.ClientBuilder.ClientOrDie("clo-node-ip-controller"),
					controllerContext.InformerFactory,
					clo.AddressManager(),
					clo.ProjectID(),
					5*time.Minute, // Resync period
				)
				go c.Run(ctx)
				return c, true, nil
			}
		},
	}

	return controllerInitializers
}

func cloudInitializer(config *config.CompletedConfig) cloudprovider.Interface {
	cloudConfig := config.ComponentConfig.KubeCloudShared.CloudProvider
	cloudConfig.Name = cloprovider.ProviderName

	// initialize cloud provider with the cloud provider name and config file provided
	cloud, err := cloudprovider.InitCloudProvider(cloudConfig.Name, cloudConfig.CloudConfigFile)
	if err != nil {
		klog.Fatalf("Cloud provider could not be initialized: %v", err)
	}
	if cloud == nil {
		klog.Fatalf("Cloud provider is nil")
	}

	if !cloud.HasClusterID() {
		if config.ComponentConfig.KubeCloudShared.AllowUntaggedCloud {
			klog.Warning("detected a cluster without a ClusterID.  A ClusterID will be required in the future.  Please tag your cluster to avoid any future issues")
		} else {
			klog.Fatalf("no ClusterID found.  A ClusterID is required for the cloud provider to function properly.  This check can be bypassed by setting the allow-untagged-cloud option")
		}
	}
	return cloud
}
