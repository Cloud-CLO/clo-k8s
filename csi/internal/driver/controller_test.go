package driver

import (
	lib "clo-k8s/csi/pkg/csi"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	cloapi "github.com/clo-ru/cloapi-go-client/v3"
)

func TestCreateVolume(t *testing.T) {
	// Mock Server
	handler := http.NewServeMux()
	server := httptest.NewServer(handler)
	defer server.Close()

	client, err := cloapi.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	config := &CloudConfig{ProjectID: "test-project"}
	ctrl := &ControllerServer{CLOapi: client, Config: config}

	// Mock Server Handler
	created := false
	handler.HandleFunc("/v2/projects/test-project/volumes", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case "GET":
			resp := cloapi.ProjectVolumesListResponse{
				OK: &cloapi.PagVolumeSchema{
					Result: &[]cloapi.VolumeSchema{},
				},
			}
			_ = json.NewEncoder(w).Encode(resp.OK)
			return
		case "POST":
			created = true
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"result": {"id": "test-uuid"}}`))
			return
		}
	})

	req := &lib.CreateVolumeRequest{
		Name: "test-vol",
		VolumeCapabilities: []*lib.VolumeCapability{
			{
				AccessMode: &lib.VolumeCapability_AccessMode{
					Mode: lib.VolumeCapability_AccessMode_SINGLE_NODE_WRITER,
				},
			},
		},
		CapacityRange: &lib.CapacityRange{RequiredBytes: 10 * 1024 * 1024 * 1024},
	}

	_, err = ctrl.CreateVolume(context.Background(), req)

	if err != nil {
		// Expect Aborted
		if err.Error() != "rpc error: code = Aborted desc = Volume creation started" {
			t.Fatalf("CreateVolume failed with unexpected error: %v", err)
		}
	}

	if !created {
		t.Error("Expected VolumeCreate API call")
	}
}

func TestDeleteVolume_NotFound(t *testing.T) {
	handler := http.NewServeMux()
	server := httptest.NewServer(handler)
	defer server.Close()

	client, err := cloapi.NewClientWithResponses(server.URL)
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}

	ctrl := &ControllerServer{
		CLOapi: client,
		Config: &CloudConfig{ProjectID: "test-project"},
	}

	handler.HandleFunc("/v2/volumes/missing-vol", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":404,"message":"not found","description":"volume not found"}`))
	})

	resp, err := ctrl.DeleteVolume(context.Background(), &lib.DeleteVolumeRequest{VolumeId: "missing-vol"})
	if err != nil {
		t.Fatalf("Expected nil error on 404 DeleteVolume, got: %v", err)
	}
	if resp == nil {
		t.Fatal("Expected non-nil DeleteVolumeResponse")
	}
}
