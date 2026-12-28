package proxy

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"fmt"
	"io"
	"os/exec"
)

// Release builds include the static Linux executable. Plain go build can
// instead build the exact embedded listener source inside Docker.
//
//go:embed listener/main.go listener*
var listenerFiles embed.FS

func listenerImage() (string, error) {
	data, err := listenerFiles.ReadFile("listener.gz")
	file := "listener"
	dockerfile := "FROM scratch\nCOPY listener /listener\nENTRYPOINT [\"/listener\"]\n"
	if err != nil {
		file = "main.go"
		data, err = listenerFiles.ReadFile("listener/main.go")
		if err != nil {
			return "", err
		}
		dockerfile = "FROM golang:1.26 AS build\nCOPY main.go /main.go\nRUN CGO_ENABLED=0 go build -ldflags='-s -w' -o /listener /main.go\nFROM scratch\nCOPY --from=build /listener /listener\nENTRYPOINT [\"/listener\"]\n"
	}
	digest := sha256.Sum256(data)
	tag := fmt.Sprintf("kool-edge-go:%x", digest[:10])
	if exec.Command("docker", "image", "inspect", tag).Run() == nil {
		return tag, nil
	}
	if file == "listener" {
		r, e := gzip.NewReader(bytes.NewReader(data))
		if e != nil {
			return "", e
		}
		defer func() { _ = r.Close() }()
		data, err = io.ReadAll(r)
		if err != nil {
			return "", err
		}
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range map[string][]byte{"Dockerfile": []byte(dockerfile), file: data} {
		if err = tw.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: int64(len(body))}); err != nil {
			return "", err
		}
		if _, err = tw.Write(body); err != nil {
			return "", err
		}
	}
	if err = tw.Close(); err != nil {
		return "", err
	}
	cmd := exec.Command("docker", "build", "-q", "-t", tag, "-")
	cmd.Stdin = &buf
	if out, e := cmd.CombinedOutput(); e != nil {
		return "", fmt.Errorf("build listener: %w: %s", e, out)
	}
	return tag, nil
}
