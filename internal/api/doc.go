// Package api holds the request and response types of the API contract in
// api/openapi.json.
package api

//go:generate go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 -config ../../api/oapi-codegen.yaml -o types.gen.go ../../api/openapi.json
