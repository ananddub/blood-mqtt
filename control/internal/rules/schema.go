package rules

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	avro "github.com/hamba/avro/v2"
	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	"blood-mqtt/control/internal/types"
)

// Schema is a registry entry. Definition is a JSON Schema document, an Avro
// schema, or a base64 FileDescriptorSet (protoc --descriptor_set_out).
type Schema struct {
	Name       string `json:"name" validate:"required,maxbytes=64"`
	Type       string `json:"type" validate:"required,oneof=json avro protobuf"` // json, avro, protobuf
	Definition string `json:"definition" validate:"required"`
	Message    string `json:"message,omitempty" validate:"required_if=Type protobuf"` // protobuf: full message name
}

// decoder validates a payload and returns it as a JSON value.
type decoder func([]byte) (any, error)

var ErrNoSchema = errors.New("there is no schema with this name")

// noLoader keeps a JSON Schema from reading files or the network through $ref.
type noLoader struct{}

func (noLoader) Load(url string) (any, error) {
	return nil, errors.New("external $ref is not allowed")
}

func compileSchema(s Schema) (decoder, error) {
	if !types.NamePattern.MatchString(s.Name) {
		return nil, errors.New("the name must be 1 to 64 letters, digits, '_', '-' or '.'")
	}
	switch s.Type {
	case "json":
		doc, err := jsonschema.UnmarshalJSON(strings.NewReader(s.Definition))
		if err != nil {
			return nil, errors.New("the definition is not JSON")
		}
		c := jsonschema.NewCompiler()
		c.UseLoader(noLoader{})
		if err := c.AddResource("mem:///schema.json", doc); err != nil {
			return nil, err
		}
		compiled, err := c.Compile("mem:///schema.json")
		if err != nil {
			return nil, fmt.Errorf("invalid JSON Schema: %v", err)
		}
		return func(b []byte) (any, error) {
			v, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
			if err != nil {
				return nil, errors.New("the payload is not JSON")
			}
			if err := compiled.Validate(v); err != nil {
				return nil, err
			}
			var plain any
			return plain, json.Unmarshal(b, &plain)
		}, nil
	case "avro":
		a, err := avro.Parse(s.Definition)
		if err != nil {
			return nil, fmt.Errorf("invalid Avro schema: %v", err)
		}
		api := avro.Config{MaxByteSliceSize: 1 << 20, MaxSliceAllocSize: 100_000}.Freeze()
		return func(b []byte) (v any, err error) {
			defer recovered(&err)
			r := bytes.NewReader(b)
			if err := api.NewDecoder(a, r).Decode(&v); err != nil {
				return nil, errors.New("the payload does not fit the Avro schema")
			}
			// Through JSON, so that numbers are what the rules expect.
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			var plain any
			return plain, json.Unmarshal(raw, &plain)
		}, nil
	case "protobuf":
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s.Definition))
		set := &descriptorpb.FileDescriptorSet{}
		if err != nil || proto.Unmarshal(raw, set) != nil {
			return nil, errors.New("the definition must be a base64 FileDescriptorSet")
		}
		files, err := protodesc.NewFiles(set)
		if err != nil {
			return nil, fmt.Errorf("invalid descriptor set: %v", err)
		}
		d, err := files.FindDescriptorByName(protoreflect.FullName(s.Message))
		md, ok := d.(protoreflect.MessageDescriptor)
		if err != nil || !ok {
			return nil, errors.New("message must name a message of the descriptor set")
		}
		return func(b []byte) (any, error) {
			m := dynamicpb.NewMessage(md)
			if err := proto.Unmarshal(b, m); err != nil {
				return nil, errors.New("the payload is not this protobuf message")
			}
			// Unknown fields mean it was some other message.
			if len(m.GetUnknown()) > 0 {
				return nil, errors.New("the payload has fields the message does not")
			}
			out, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
			if err != nil {
				return nil, err
			}
			var v any
			return v, json.Unmarshal(out, &v)
		}, nil
	}
	return nil, errors.New("type must be json, avro or protobuf")
}

func recovered(err *error) {
	if r := recover(); r != nil {
		*err = errors.New("the payload could not be decoded")
	}
}

// Schemas is the registry.
type Schemas struct {
	mu   sync.RWMutex
	list []Schema
	byID map[string]decoder
}

func NewSchemas(list []Schema) (*Schemas, error) {
	s := &Schemas{byID: map[string]decoder{}}
	for _, x := range list {
		d, err := compileSchema(x)
		if err != nil {
			return nil, fmt.Errorf("schema %q: %w", x.Name, err)
		}
		s.list, s.byID[x.Name] = append(s.list, x), d
	}
	return s, nil
}

// Decode validates payload against the named schema.
func (s *Schemas) Decode(name string, payload []byte) (any, error) {
	s.mu.RLock()
	d := s.byID[name]
	s.mu.RUnlock()
	if d == nil {
		return nil, fmt.Errorf("%w: %s", ErrNoSchema, name)
	}
	return d(payload)
}

func (s *Schemas) Has(name string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.byID[name] != nil
}

func (s *Schemas) List() []Schema {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]Schema{}, s.list...)
}

// Put adds or replaces a schema; save persists the new list first.
func (s *Schemas) Put(x Schema, save func([]Schema) error) error {
	d, err := compileSchema(x)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(s.list), func(o Schema) bool { return o.Name == x.Name })
	next = append(next, x)
	if err := save(next); err != nil {
		return &types.SaveError{Err: err}
	}
	s.list, s.byID[x.Name] = next, d
	return nil
}

func (s *Schemas) Delete(name string, save func([]Schema) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID[name] == nil {
		return ErrNoSchema
	}
	next := slices.DeleteFunc(slices.Clone(s.list), func(o Schema) bool { return o.Name == name })
	if err := save(next); err != nil {
		return &types.SaveError{Err: err}
	}
	s.list = next
	delete(s.byID, name)
	return nil
}
