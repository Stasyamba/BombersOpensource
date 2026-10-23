// Package httpgen keeps the compiler environment for generated HTTP fixtures.
package httpgen

// oapi-codegen emits runtime.JSONMerge for oneOf model helpers. The fixture
// compiler builds temporary generated files under this isolated module; this
// import keeps their required runtime available after go mod tidy.
import _ "github.com/oapi-codegen/runtime"
