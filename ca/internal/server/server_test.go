package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"clo-k8s/ca/internal/config"
	cloapi "github.com/clo-ru/cloapi-go-client/v3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestNew(t *testing.T) {
	client, _ := cloapi.NewClientWithResponses("http://localhost")
	cfg := &config.CloudConfig{}

	// This is expected to fail compilation initially as New signature needs update
	srv := New(client, cfg)

	if srv == nil {
		t.Fatal("New returned nil")
	}
}

func TestResolveAutoscalerImageID(t *testing.T) {
	ctx := context.Background()

	t.Run("explicit CAimage overrides API lookup", func(t *testing.T) {
		srv := &externalGrpcServer{
			config: &config.CloudConfig{
				ProjectID: "test-project",
				CAimage:   "explicit-uuid",
			},
		}
		id, err := srv.resolveAutoscalerImageID(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if id != "explicit-uuid" {
			t.Fatalf("expected explicit-uuid, got %s", id)
		}
	})

	newMockServer := func(images []cloapi.SchemasResponseV2ImageImageSchema) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v2/projects/test-project/images" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(cloapi.PagImageSchema{
				Count:  len(images),
				Result: &images,
			})
		}))
	}

	t.Run("exact match for default ubuntu 26", func(t *testing.T) {
		ts := newMockServer([]cloapi.SchemasResponseV2ImageImageSchema{
			{
				Id:   "img-old",
				Name: "Ubuntu 24",
				OperationSystem: cloapi.OperationSystemSchema{
					Distribution: "ubuntu",
					Version:      "24",
				},
			},
			{
				Id:   "img-26",
				Name: "Ubuntu 26",
				OperationSystem: cloapi.OperationSystemSchema{
					Distribution: "ubuntu",
					Version:      "26",
				},
			},
		})
		defer ts.Close()

		client, _ := cloapi.NewClientWithResponses(ts.URL)
		srv := &externalGrpcServer{
			cloApi: client,
			config: &config.CloudConfig{ProjectID: "test-project"},
		}
		id, err := srv.resolveAutoscalerImageID(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if id != "img-26" {
			t.Fatalf("expected img-26, got %s", id)
		}
	})

	t.Run("minor version prefix match", func(t *testing.T) {
		ts := newMockServer([]cloapi.SchemasResponseV2ImageImageSchema{
			{
				Id:   "img-26-04",
				Name: "Ubuntu 26.04 LTS",
				OperationSystem: cloapi.OperationSystemSchema{
					Distribution: "ubuntu",
					Version:      "26.04",
				},
			},
		})
		defer ts.Close()

		client, _ := cloapi.NewClientWithResponses(ts.URL)
		srv := &externalGrpcServer{
			cloApi: client,
			config: &config.CloudConfig{
				ProjectID:           "test-project",
				CAimageDistribution: "ubuntu",
				CAimageVersion:      "26",
			},
		}
		id, err := srv.resolveAutoscalerImageID(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if id != "img-26-04" {
			t.Fatalf("expected img-26-04, got %s", id)
		}
	})

	t.Run("reverse minor version prefix match", func(t *testing.T) {
		ts := newMockServer([]cloapi.SchemasResponseV2ImageImageSchema{
			{
				Id:   "img-os",
				Name: "Ubuntu 26",
				OperationSystem: cloapi.OperationSystemSchema{
					Distribution: "ubuntu",
					Version:      "26",
				},
			},
		})
		defer ts.Close()

		client, _ := cloapi.NewClientWithResponses(ts.URL)
		srv := &externalGrpcServer{
			cloApi: client,
			config: &config.CloudConfig{
				ProjectID:           "test-project",
				CAimageDistribution: "ubuntu",
				CAimageVersion:      "26.04",
			},
		}
		id, err := srv.resolveAutoscalerImageID(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if id != "img-os" {
			t.Fatalf("expected img-os, got %s", id)
		}
	})

	t.Run("not found returns error", func(t *testing.T) {
		ts := newMockServer([]cloapi.SchemasResponseV2ImageImageSchema{
			{
				Id:   "img-other",
				Name: "Debian 12",
				OperationSystem: cloapi.OperationSystemSchema{
					Distribution: "debian",
					Version:      "12",
				},
			},
		})
		defer ts.Close()

		client, _ := cloapi.NewClientWithResponses(ts.URL)
		srv := &externalGrpcServer{
			cloApi: client,
			config: &config.CloudConfig{ProjectID: "test-project"},
		}
		_, err := srv.resolveAutoscalerImageID(ctx)
		if err == nil {
			t.Fatal("expected error when image is not found")
		}
	})

	t.Run("live CLO API check", func(t *testing.T) {
		token := os.Getenv("CLO_TEST_TOKEN")
		projectID := os.Getenv("CLO_TEST_PROJECT_ID")
		if token == "" || projectID == "" {
			t.Skip("CLO_TEST_TOKEN / CLO_TEST_PROJECT_ID not set")
		}
		client, err := cloapi.New(token)
		if err != nil {
			t.Fatalf("failed to create cloapi client: %v", err)
		}
		const expectedID = "806cf381-9e7e-4b00-b0e1-ab611d4371b6"
		cases := []struct {
			dist string
			ver  string
		}{
			{"", ""},
			{"ubuntu", "26"},
			{"ubuntu", "26.04"},
		}
		for _, tc := range cases {
			srv := &externalGrpcServer{
				cloApi: client,
				config: &config.CloudConfig{
					ProjectID:           projectID,
					CAimageDistribution: tc.dist,
					CAimageVersion:      tc.ver,
				},
			}
			id, err := srv.resolveAutoscalerImageID(ctx)
			if err != nil {
				t.Fatalf("resolveAutoscalerImageID(%q, %q) failed: %v", tc.dist, tc.ver, err)
			}
			if id != expectedID {
				t.Fatalf("resolveAutoscalerImageID(%q, %q) = %s, want %s", tc.dist, tc.ver, id, expectedID)
			}
			t.Logf("resolveAutoscalerImageID(%q, %q) -> %s", tc.dist, tc.ver, id)
		}
	})
}

func TestGetOrCreateBootstrapToken(t *testing.T) {
	ctx := context.Background()
	futureExp := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)

	t.Run("skips auxiliary token without authentication and signing usage", func(t *testing.T) {
		auxSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "bootstrap-token-6rapyz",
				Namespace: "kube-system",
			},
			Type: "bootstrap.kubernetes.io/token",
			Data: map[string][]byte{
				"token-id":          []byte("6rapyz"),
				"token-secret":      []byte("chp6l1h8nhf9me81"),
				"expiration":        []byte(futureExp),
				"auth-extra-groups": []byte("system:bootstrappers:kubeadm:default-node-token"),
				"description":       []byte("Proxy for managing TTL for the kubeadm-certs secret"),
			},
		}
		validSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "bootstrap-token-8ce8ef",
				Namespace: "kube-system",
			},
			Type: "bootstrap.kubernetes.io/token",
			Data: map[string][]byte{
				"token-id":                       []byte("8ce8ef"),
				"token-secret":                   []byte("9644785f7791c710"),
				"expiration":                     []byte(futureExp),
				"usage-bootstrap-authentication": []byte("true"),
				"usage-bootstrap-signing":        []byte("true"),
				"auth-extra-groups":              []byte("system:bootstrappers:kubeadm:default-node-token"),
			},
		}

		client := fake.NewClientset(auxSecret, validSecret)
		srv := &externalGrpcServer{k8sClient: client}

		got, err := srv.createJoinToken(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != "8ce8ef.9644785f7791c710" {
			t.Fatalf("expected 8ce8ef.9644785f7791c710, got %s", got)
		}
	})

	t.Run("creates new token when only auxiliary token exists", func(t *testing.T) {
		auxSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "bootstrap-token-6rapyz",
				Namespace: "kube-system",
			},
			Type: "bootstrap.kubernetes.io/token",
			Data: map[string][]byte{
				"token-id":     []byte("6rapyz"),
				"token-secret": []byte("chp6l1h8nhf9me81"),
				"expiration":   []byte(futureExp),
			},
		}

		client := fake.NewClientset(auxSecret)
		srv := &externalGrpcServer{k8sClient: client}

		got, err := srv.createJoinToken(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got == "6rapyz.chp6l1h8nhf9me81" {
			t.Fatalf("expected newly created token, not auxiliary token %s", got)
		}
	})
}
