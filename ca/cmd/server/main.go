package main

import (
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net"
	"os"
	"time"

	"clo-k8s/pkg/util/klogadapter"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
	"gopkg.in/yaml.v3"
	"k8s.io/klog/v2"

	"clo-k8s/ca/internal/config"
	"clo-k8s/ca/internal/server"
	pb "clo-k8s/ca/pkg/externalgrpc"
)

var (
	cloudConfig = flag.String("cloud-config", "/etc/kubernetes/cloud-config", "Path to cloud config file")
	port        = flag.Int("port", 8086, "The port to listen on")
)

func main() {
	// Initialize klog flags and enable stderr logging by default
	klog.InitFlags(nil)
	_ = flag.Set("logtostderr", "true")
	_ = flag.Set("v", "4")
	flag.Parse()

	cfg, err := buildConfigFromK8s(*cloudConfig)
	if err != nil {
		klog.Fatalf("failed to load cloud config: %v", err)
	}

	cloapi, err := NewCloClient(cfg)
	if err != nil {
		klog.Fatalf("failed to init clo api client: %v", err)
	}

	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", *port))
	if err != nil {
		log.Fatalf("failed to listen: %v", err)
	}

	// KeepAlive parameters to ensure connection health
	kaParams := keepalive.ServerParameters{
		Time:              10 * time.Second, // Ping the client if it is idle for 10 seconds to ensure the connection is still active
		Timeout:           5 * time.Second,  // Wait 5 second for the ping ack before assuming the connection is dead
		MaxConnectionIdle: 5 * time.Minute,  // If a client is idle for 5 minutes, send a GOAWAY
	}

	s := grpc.NewServer(grpc.KeepaliveParams(kaParams))
	srv := server.New(cloapi, cfg)
	pb.RegisterCloudProviderServer(s, srv)

	log.Printf("Starting gRPC server on port %d", *port)
	if err := s.Serve(lis); err != nil {
		log.Fatalf("failed to serve: %v", err)
	}
}

// get data from k8s
func buildConfigFromK8s(configPath string) (*config.CloudConfig, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}

	var cfg config.CloudConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func NewCloClient(cfg *config.CloudConfig) (*cloapi.ClientWithResponses, error) {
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
