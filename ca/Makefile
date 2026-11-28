.PHONY: proto

proto:
	protoc --go_out=. --go_opt=paths=source_relative \
	--go-grpc_out=. --go-grpc_opt=paths=source_relative \
	proto/externalgrpc.proto
	mv proto/externalgrpc_grpc.pb.go pkg/externalgrpc/
	mv proto/externalgrpc.pb.go pkg/externalgrpc/
