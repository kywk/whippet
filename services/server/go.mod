module github.com/whippet/whippet/services/server

go 1.23.0

require (
	github.com/gorilla/websocket v1.5.3
	github.com/lib/pq v1.10.9
	github.com/modelcontextprotocol/go-sdk v1.3.1
	golang.org/x/net v0.35.0
)

require (
	github.com/google/safeopen v0.0.0-20260327150837-43626d6f4685 // indirect
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.2 // indirect
	go.yaml.in/yaml/v3 v3.0.4 // indirect
	golang.org/x/text v0.22.0 // indirect
)

require (
	github.com/google/jsonschema-go v0.4.2 // indirect
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.3 // indirect
	github.com/whippet/corgi/sdks/go v0.0.0
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	golang.org/x/oauth2 v0.30.0 // indirect
	golang.org/x/sys v0.35.0 // indirect
)

replace github.com/whippet/corgi/sdks/go => ../../third_party/corgi-sdk-go
