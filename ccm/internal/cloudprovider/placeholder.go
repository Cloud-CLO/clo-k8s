package cloudprovider

import cloudprovider "k8s.io/cloud-provider"

func (m *cloCloud) Instances() (cloudprovider.Instances, bool) {
	return nil, false
}

func (m *cloCloud) Zones() (cloudprovider.Zones, bool) {
	return nil, false
}

func (m *cloCloud) Clusters() (cloudprovider.Clusters, bool) {
	return nil, false
}

func (m *cloCloud) Routes() (cloudprovider.Routes, bool) {
	return nil, false
}
