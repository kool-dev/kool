package cloud

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// ComposeBuild is a docker-compose service's build as kool.cloud.yml
// takes it: a context folder as it is, or a map of its context (the project
// root when it names none), dockerfile and args, the keys kool cloud deploy
// passes to docker build. dockerfile is the Dockerfile it builds, for setup
// to check it exists; dropped are the docker-compose build keys that
// kool.cloud.yml has no use for. Arg values are strings, as docker build
// takes them.
func ComposeBuild(build interface{}) (out interface{}, dockerfile string, dropped []string, err error) {
	var entries map[string]interface{}

	switch b := build.(type) {
	case string:
		context := strings.TrimSpace(b)
		if context == "" {
			context = "."
		}
		return context, filepath.Join(context, "Dockerfile"), nil, nil
	case map[string]interface{}:
		entries = b
	case map[interface{}]interface{}:
		entries = make(map[string]interface{}, len(b))
		for key, value := range b {
			entries[fmt.Sprint(key)] = value
		}
	default:
		err = fmt.Errorf("build must be a folder or a map of context, dockerfile and args, not %v", build)
		return
	}

	context, _ := entries["context"].(string)
	if context = strings.TrimSpace(context); context == "" {
		context = "."
	}
	config := map[string]interface{}{"context": context}
	dockerfile = filepath.Join(context, "Dockerfile")

	if name, isString := entries["dockerfile"].(string); isString && strings.TrimSpace(name) != "" {
		config["dockerfile"] = name
		// docker-compose reads it from the context folder
		if dockerfile = name; !filepath.IsAbs(name) {
			dockerfile = filepath.Join(context, name)
		}
	}

	if raw, has := entries["args"]; has && raw != nil {
		args := map[string]interface{}{}
		// a KEY without a value takes it from the shell when it is set,
		// and leaves the Dockerfile's default otherwise, which
		// kool.cloud.yml has no way to say: it is left out, with a note
		add := func(key string, value interface{}) {
			if value == nil {
				dropped = append(dropped, "args."+key)
				return
			}
			args[key] = fmt.Sprint(value)
		}
		switch list := raw.(type) {
		case map[string]interface{}:
			for key, value := range list {
				add(key, value)
			}
		case map[interface{}]interface{}:
			for key, value := range list {
				add(fmt.Sprint(key), value)
			}
		case []interface{}:
			// KEY=value
			for _, item := range list {
				if key, value, hasValue := strings.Cut(fmt.Sprint(item), "="); hasValue {
					add(key, value)
				} else {
					add(key, nil)
				}
			}
		}
		if len(args) > 0 {
			config["args"] = args
		}
	}

	for key := range entries {
		switch key {
		case "context", "dockerfile", "args":
		default:
			dropped = append(dropped, key)
		}
	}
	slices.Sort(dropped)

	return config, dockerfile, dropped, nil
}
