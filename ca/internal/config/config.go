package config

type CloudConfig struct {
	ApiToken             string `yaml:"apiToken"`
	ApiUrl               string `yaml:"apiUrl"`
	HttpTimeout          int    `yaml:"httpTimeout"`
	ProjectID            string `yaml:"projectID"`
	ClusterID            string `yaml:"clusterID"`
	CAimage              string `yaml:"autoscalerImageID"`
	BootstrapUrl         string `yaml:"bootstrapUrl"`
	CAimageDistribution  string `yaml:"autoscalerImageDistribution"`
	CAimageVersion       string `yaml:"autoscalerImageVersion"`
	ControlPlaneEndpoint string `yaml:"controlPlaneEndpoint"`
}
