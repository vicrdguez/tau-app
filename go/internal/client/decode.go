package client

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// Decoders take one materialized document or a call's result/refused payload.
// Neither envelopes nor ops are applied here. Results own their slice backing
// arrays; decoding a new snapshot never edits an older one.
type object map[string]any

func decodeObject(data []byte) (object, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v object
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	if v == nil {
		return nil, errors.New("expected an object")
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, errors.New("unexpected data after object")
	}
	return v, nil
}

func obj(v any) object {
	x, _ := v.(map[string]any)
	return x
}

func array(v any) []any {
	x, _ := v.([]any)
	return x
}

func str(v any) string {
	x, _ := v.(string)
	return x
}

func yes(v any) bool {
	x, _ := v.(bool)
	return x
}

func unsigned(v any) uint64 {
	u, _ := readUint(v)
	return u
}

func readUint(v any) (uint64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	if err != nil {
		return 0, false
	}
	return u, true
}

func stamp(v any) Stamp {
	n, ok := v.(json.Number)
	if !ok {
		return Stamp{}
	}
	ms, err := n.Int64()
	if err != nil {
		return Stamp{}
	}
	return Stamp{Millis: ms, Present: true}
}

func scalar(v any, present bool) Scalar {
	switch x := v.(type) {
	case string:
		return Scalar{Kind: StringScalar, Text: x}
	case bool:
		return Scalar{Kind: BoolScalar, Bool: x}
	case json.Number:
		return Scalar{Kind: NumberScalar, Number: string(x)}
	case nil:
		if present {
			return Scalar{Kind: NullScalar}
		}
	}
	return Scalar{}
}

func scalarField(o object, key string) Scalar {
	v, ok := o[key]
	return scalar(v, ok)
}

func displayJSON(v any) string {
	// All values here came from decodeObject and are JSON-marshalable.
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

type page[T any] struct {
	Items []T
	Next  string // the server's cursor, unchanged
}

func readItems(data []byte) ([]any, string, error) {
	o, err := decodeObject(data)
	if err != nil {
		return nil, "", err
	}
	items := array(o["items"])
	if items == nil {
		return nil, "", errors.New("expected items array")
	}
	return items, str(o["next"]), nil
}

func decodePage[T any](data []byte, read func(object) (T, error)) (page[T], error) {
	items, next, err := readItems(data)
	if err != nil {
		return page[T]{}, err
	}
	p := page[T]{Items: make([]T, 0, len(items)), Next: next}
	for i, item := range items {
		row, err := read(obj(item))
		if err != nil {
			return page[T]{}, fmt.Errorf("item %d: %w", i, err)
		}
		p.Items = append(p.Items, row)
	}
	return p, nil
}
