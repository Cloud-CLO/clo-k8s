package cloudprovider

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestInstancesV2_InitializeNode(t *testing.T) {
	ctx := context.Background()
	projectID := "test-project-123"
	cloud := &cloCloud{
		projectID: projectID,
	}
	inst := &instancesV2{cloud: cloud}

	t.Run("InitializeNode adds correct labels", func(t *testing.T) {
		node := &v1.Node{
			ObjectMeta: metav1.ObjectMeta{
				Name: "test-node",
				Labels: map[string]string{
					"existing": "label",
				},
			},
		}

		err := inst.InitializeNode(ctx, node)
		assert.NoError(t, err)

		assert.Equal(t, "clo", node.Labels[LabelNodeHostType])
		assert.Equal(t, projectID, node.Labels[LabelNodeProjectID])
		assert.Equal(t, "label", node.Labels["existing"])
	})
}
