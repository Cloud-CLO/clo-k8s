package driver

type CloudConfig struct {
	ApiToken    string `yaml:"apiToken"`
	ApiUrl      string `yaml:"apiUrl"`
	HttpTimeout int    `yaml:"httpTimeout"`
	ProjectID   string `yaml:"projectID"`
	ClusterID   string `yaml:"clusterID"`
}
