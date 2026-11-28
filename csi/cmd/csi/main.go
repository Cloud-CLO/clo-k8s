package main

import (
	"clo-k8s/csi/internal/driver"
	lib "clo-k8s/csi/pkg/csi"
	"clo-k8s/pkg/util/klogadapter"
	"flag"
	"log/slog"
	"net"
	"os"
	"time"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"google.golang.org/grpc"
	"gopkg.in/yaml.v3"
	"k8s.io/klog/v2"
)

var (
	cloudConfig = flag.String("cloud-config", "/etc/kubernetes/cloud-config", "Path to cloud config file")
)

func main() {
	flag.Parse()

	endpoint := os.Getenv("CSI_ENDPOINT")
	if err := os.Remove(endpoint); err != nil && !os.IsNotExist(err) {
		klog.Warningf("failed to remove endpoint: %v", err)
	}

	lis, err := net.Listen("unix", endpoint)
	if err != nil {
		klog.Fatalf("failed to listen: %v", err)
	}

	cfg, err := buildConfigFromK8s(*cloudConfig)
	if err != nil {
		klog.Fatalf("failed to load cloud config: %v", err)
	}

	cloapi, err := NewCloClient(cfg)
	if err != nil {
		klog.Fatalf("failed to init clo api client: %v", err)
	}

	grpcServer := grpc.NewServer()
	lib.RegisterIdentityServer(grpcServer, &driver.IdentityServer{CLOapi: cloapi, Config: cfg})
	lib.RegisterControllerServer(grpcServer, &driver.ControllerServer{CLOapi: cloapi, Config: cfg})
	lib.RegisterNodeServer(grpcServer, &driver.NodeServer{CLOapi: cloapi, Config: cfg})

	klog.Infof("CLO CSI Driver started on %s", endpoint)

	if err := grpcServer.Serve(lis); err != nil {
		klog.Fatalf("failed to serve: %v", err)
	}
}

// get data from k8s
func buildConfigFromK8s(configPath string) (*driver.CloudConfig, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}

	var cfg driver.CloudConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func NewCloClient(cfg *driver.CloudConfig) (*cloapi.ClientWithResponses, error) {
	logger := slog.New(klogadapter.New())
	opts := []cloapi.Option{
		cloapi.WithLogger(logger),
	}
	if cfg.ApiUrl != "" {
		opts = append(opts, cloapi.WithBaseURL(cfg.ApiUrl))
	}
	if cfg.HttpTimeout > 0 {
		opts = append(opts, cloapi.WithTimeout(time.Duration(cfg.HttpTimeout)*time.Second))
	}
	return cloapi.New(cfg.ApiToken, opts...)
}
