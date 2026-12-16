package cloud

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestComposeBuild(t *testing.T) {
	build, dockerfile, dropped, err := ComposeBuild(map[interface{}]interface{}{
		"context":    "./api",
		"dockerfile": "Dockerfile.prod",
		"args":       map[interface{}]interface{}{"N": 1},
		"cache_from": []interface{}{"x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"context": "./api", "dockerfile": "Dockerfile.prod", "args": map[string]interface{}{"N": "1"}}
	if !reflect.DeepEqual(build, want) {
		t.Errorf("expected %#v, got %#v", want, build)
	}
	if dockerfile != filepath.Join("api", "Dockerfile.prod") {
		t.Errorf("docker-compose reads dockerfile from the context, got %q", dockerfile)
	}
	if !reflect.DeepEqual(dropped, []string{"cache_from"}) {
		t.Errorf("expected cache_from dropped, got %v", dropped)
	}

	// docker build takes strings: a number, a boolean are written as such
	build, _, dropped, _ = ComposeBuild(map[string]interface{}{"args": map[string]interface{}{"ON": true, "EMPTY": nil}})
	if !reflect.DeepEqual(build, map[string]interface{}{"context": ".", "args": map[string]interface{}{"ON": "true"}}) || !reflect.DeepEqual(dropped, []string{"args.EMPTY"}) {
		t.Errorf("unexpected %#v, dropped %v", build, dropped)
	}

	if _, _, _, err := ComposeBuild([]interface{}{"."}); err == nil {
		t.Error("expected a build that is neither a folder nor a map refused")
	}
}
