// Package apidoc is the OpenAPI document served by the control API.
package apidoc

import _ "embed"

// OpenAPI is the OpenAPI 3 description of /api/v1.
//
//go:embed openapi.yaml
var OpenAPI []byte
