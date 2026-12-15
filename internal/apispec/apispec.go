// Package apispec holds the OpenAPI description of /api/v1, the contract
// between the server and the web app. The TypeScript client in web/src/api
// is generated from it (`npm run gen:api` in web/).
package apispec

import _ "embed"

// OpenAPI is openapi.yaml.
//
//go:embed openapi.yaml
var OpenAPI []byte
