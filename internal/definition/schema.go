package definition

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

var schemas = struct {
	sync.Mutex
	compiled map[string]*jsonschema.Schema
}{compiled: map[string]*jsonschema.Schema{}}

func compileSchema(source []byte) (*jsonschema.Schema, error) {
	digest := sha256.Sum256(source)
	key := hex.EncodeToString(digest[:])

	schemas.Lock()
	defer schemas.Unlock()

	if compiled, found := schemas.compiled[key]; found {
		return compiled, nil
	}

	var document any
	if err := json.Unmarshal(source, &document); err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(schemaResourceName, document); err != nil {
		return nil, err
	}
	compiled, err := compiler.Compile(schemaResourceName)
	if err != nil {
		return nil, err
	}
	schemas.compiled[key] = compiled
	return compiled, nil
}

func compiledSchemas() int {
	schemas.Lock()
	defer schemas.Unlock()
	return len(schemas.compiled)
}
