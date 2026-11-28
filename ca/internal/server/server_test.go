package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"clo-k8s/ca/internal/config"
	cloapi "github.com/clo-ru/cloapi-go-client/v3"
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
