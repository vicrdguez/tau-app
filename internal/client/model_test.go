package client

import (
	"reflect"
	"testing"
)

func TestModelFlatness(t *testing.T) {
	containers := map[reflect.Type]bool{
		reflect.TypeFor[Conv](): true, reflect.TypeFor[Project](): true,
		reflect.TypeFor[Series](): true,
	}
	var walk func(reflect.Type, string, bool)
	walk = func(typ reflect.Type, path string, allowSlices bool) {
		switch typ.Kind() {
		case reflect.Struct:
			for i := 0; i < typ.NumField(); i++ {
				f := typ.Field(i)
				field := path + "." + f.Name
				child := f.Type
				if allowSlices && child.Kind() == reflect.Slice {
					child = child.Elem()
					field += "[]"
				}
				walk(child, field, allowSlices && containers[child])
			}
		case reflect.Array:
			walk(typ.Elem(), path+"[]", false)
		case reflect.Bool, reflect.String,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64:
		default:
			t.Errorf("%s: %s is not flat", path, typ)
		}
	}
	walk(reflect.TypeFor[Model](), "Model", true)
}
