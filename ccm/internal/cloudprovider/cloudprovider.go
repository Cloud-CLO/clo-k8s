package cloudprovider

import (
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"clo-k8s/pkg/util/klogadapter"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"

	"gopkg.in/yaml.v3"
	"k8s.io/client-go/kubernetes"
	cloudprovider "k8s.io/cloud-provider"
	"k8s.io/klog/v2"
)

const ProviderName = "clo"

type existsCacheEntry struct {
	exists    bool
	timestamp time.Time
}

type metadataCacheEntry struct {
	metadata  *cloudprovider.InstanceMetadata
	timestamp time.Time
}

type cloCloud struct {
	clusterID         string
	projectID         string
	client            cloapi.ClientWithResponsesInterface // CLO API client
	kubeClient        kubernetes.Interface                // Kubernetes API client
	addressManager    AddressManager
	existsCache       map[string]existsCacheEntry
	existsCacheLock   sync.RWMutex
	metadataCache     map[string]metadataCacheEntry
	metadataCacheLock sync.RWMutex
	addressCache      *cloapi.ProjectAddressesListResponse
	addressCacheTime  time.Time
	addressCacheLock  sync.RWMutex
}

type CloudConfig struct {
	ApiToken    string `yaml:"apiToken"`
	ApiUrl      string `yaml:"apiUrl"`
	HttpTimeout int    `yaml:"httpTimeout"`
	ClusterID   string `yaml:"clusterID"`
	ProjectID   string `yaml:"projectID"`
}

func NewProvider(config io.Reader) (cloudprovider.Interface, error) {
	var cloudConfig CloudConfig
	if config == nil {
		return nil, fmt.Errorf("cloud config is required")
	}

	content, err := io.ReadAll(config)
	if err != nil {
		return nil, fmt.Errorf("failed to read cloud config: %w", err)
	}

	err = yaml.Unmarshal(content, &cloudConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to parse yaml: %w", err)
	}

	if cloudConfig.ApiToken == "" {
		return nil, fmt.Errorf("apiToken is required in cloud-config")
	}
	if cloudConfig.ClusterID == "" {
		return nil, fmt.Errorf("clusterID is required in cloud-config")
	}
	if cloudConfig.ProjectID == "" {
		return nil, fmt.Errorf("projectID is required in cloud-config")
	}

	if cloudConfig.ApiUrl == "" {
		cloudConfig.ApiUrl = "https://api.clo.ru"
		klog.Infof("Using default API URL: %s", cloudConfig.ApiUrl)
	}
	if cloudConfig.HttpTimeout == 0 {
		cloudConfig.HttpTimeout = 300
		klog.Infof("Using default HTTP timeout: %d seconds", cloudConfig.HttpTimeout)
	}

	klog.Infof("Initializing CLO cloud provider for cluster: %s", cloudConfig.ClusterID)
	logger := slog.New(klogadapter.New())
	apiClient, err := cloapi.New(cloudConfig.ApiToken,
		cloapi.WithBaseURL(cloudConfig.ApiUrl),
		cloapi.WithTimeout(time.Duration(cloudConfig.HttpTimeout)*time.Second),
		cloapi.WithLogger(logger),
	)
	if err != nil {
		klog.Errorf("Failed to create API client: %v", err)
		return nil, err
	}

	klog.Info("CLO cloud provider initialized successfully")
	return &cloCloud{
		client:         apiClient,
		clusterID:      cloudConfig.ClusterID,
		projectID:      cloudConfig.ProjectID,
		addressManager: NewAddressManager(apiClient),
		existsCache:    make(map[string]existsCacheEntry),
		metadataCache:  make(map[string]metadataCacheEntry),
	}, nil
}

// Register the cloud provider
func init() {
	cloudprovider.RegisterCloudProvider(ProviderName, NewProvider)
}

func (m *cloCloud) Initialize(clientBuilder cloudprovider.ControllerClientBuilder, stop <-chan struct{}) {
	klog.Info("Initializing CLO cloud provider kubernetes client")
	kubeClient, err := clientBuilder.Client("clo-cloud-controller-manager")
	if err != nil {
		klog.Fatalf("Failed to create kubernetes client: %v", err)
	}
	m.kubeClient = kubeClient
	klog.Info("Kubernetes client initialized successfully")
}

func (m *cloCloud) HasClusterID() bool {
	return m.clusterID != ""
}

func (m *cloCloud) ProviderName() string {
	return ProviderName
}

func (m *cloCloud) AddressManager() AddressManager {
	return m.addressManager
}

func (m *cloCloud) ProjectID() string {
	return m.projectID
}
