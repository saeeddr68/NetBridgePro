package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func releaseAcquireFixture(
	t *testing.T,
) (releaseBuildResult, ed25519.PublicKey) {
	t.Helper()

	inputs, public, private :=
		releaseBuilderFixture(t)

	result, err := buildSignedRelease(
		"v.1.0.2", inputs, private,
	)

	if err != nil {
		t.Fatal(err)
	}

	return result, public
}

func releaseAcquireRequest() releaseUpdateRequest {
	return releaseUpdateRequest{
		Component:      "core",
		OS:             "linux",
		Arch:           "amd64",
		CurrentVersion: "1.0.0",
		Protocol:       1,
		ConfigSchema:   1,
	}
}

func releaseAcquireReader(
	result releaseBuildResult,
	calls *[]string,
) releaseAssetReader {
	return func(
		ctx context.Context,
		name string,
		limit int64,
	) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		*calls = append(*calls, name)

		switch name {
		case "manifest.json":
			return bytes.Clone(result.Manifest), nil

		case "manifest.sig":
			return bytes.Clone(result.Signature), nil
		}

		data, exists := result.Artifacts[name]

		if !exists {
			return nil, fmt.Errorf("asset not found")
		}

		return bytes.Clone(data), nil
	}
}

func TestReleaseAcquireValid(t *testing.T) {
	result, public := releaseAcquireFixture(t)

	var calls []string

	candidate, err := acquireReleaseUpdate(
		context.Background(),
		releaseAcquireRequest(),
		public,
		releaseAcquireReader(result, &calls),
	)

	if err != nil {
		t.Fatal(err)
	}

	if candidate.Artifact.Version != "1.0.1" ||
		len(calls) != 3 ||
		calls[0] != "manifest.json" ||
		calls[1] != "manifest.sig" ||
		calls[2] != "netbridge-core-linux-amd64" {
		t.Fatal("incorrect acquisition sequence")
	}
}

func TestReleaseAcquireSignatureFirst(t *testing.T) {
	result, _ := releaseAcquireFixture(t)

	other, _, err := ed25519.GenerateKey(rand.Reader)

	if err != nil {
		t.Fatal(err)
	}

	var calls []string

	_, err = acquireReleaseUpdate(
		context.Background(),
		releaseAcquireRequest(),
		other,
		releaseAcquireReader(result, &calls),
	)

	if err == nil || len(calls) != 2 {
		t.Fatal("untrusted binary download not blocked")
	}
}

func TestReleaseAcquireCompatibilityFirst(t *testing.T) {
	result, public := releaseAcquireFixture(t)

	request := releaseAcquireRequest()
	request.CurrentVersion = "1.0.1"

	var calls []string

	_, err := acquireReleaseUpdate(
		context.Background(),
		request,
		public,
		releaseAcquireReader(result, &calls),
	)

	if err == nil || len(calls) != 2 {
		t.Fatal("incompatible binary download not blocked")
	}
}

func TestReleaseAcquireTampering(t *testing.T) {
	result, public := releaseAcquireFixture(t)

	result.Artifacts["netbridge-core-linux-amd64"][0] ^= 1

	var calls []string

	_, err := acquireReleaseUpdate(
		context.Background(),
		releaseAcquireRequest(),
		public,
		releaseAcquireReader(result, &calls),
	)

	if err == nil {
		t.Fatal("tampered binary accepted")
	}
}

func TestReleaseAcquireCancelled(t *testing.T) {
	result, public := releaseAcquireFixture(t)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	var calls []string

	_, err := acquireReleaseUpdate(
		ctx,
		releaseAcquireRequest(),
		public,
		releaseAcquireReader(result, &calls),
	)

	if err == nil || len(calls) != 0 {
		t.Fatal("cancelled acquisition executed")
	}
}

func TestReleaseAcquireOffline(t *testing.T) {
	result, public := releaseAcquireFixture(t)

	destination := filepath.Join(
		t.TempDir(), "release",
	)

	if err := exportSignedRelease(
		result, public, destination,
	); err != nil {
		t.Fatal(err)
	}

	read, err := offlineReleaseReader(destination)

	if err != nil {
		t.Fatal(err)
	}

	candidate, err := acquireReleaseUpdate(
		context.Background(),
		releaseAcquireRequest(),
		public,
		read,
	)

	if err != nil {
		t.Fatal(err)
	}

	if candidate.Artifact.Version != "1.0.1" {
		t.Fatal("incorrect offline candidate")
	}

	if _, err := read(
		context.Background(), "../secret", 100,
	); err == nil {
		t.Fatal("path traversal accepted")
	}

	if _, err := read(
		context.Background(), "manifest.json", 1,
	); err == nil {
		t.Fatal("oversized offline asset accepted")
	}
}

func TestReleaseAcquireOfflineSymlink(t *testing.T) {
	dir := t.TempDir()

	target := filepath.Join(dir, "target")

	if err := os.WriteFile(
		target, []byte("test"), 0600,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(
		target, filepath.Join(dir, "manifest.json"),
	); err != nil {
		t.Skip("symbolic links unavailable")
	}

	read, err := offlineReleaseReader(dir)

	if err != nil {
		t.Fatal(err)
	}

	if _, err := read(
		context.Background(), "manifest.json", 100,
	); err == nil {
		t.Fatal("symbolic asset accepted")
	}
}

func TestReleaseAcquireURLPolicy(t *testing.T) {
	valid := []string{
		"https://github.com/test/repo",
		"https://release-assets.githubusercontent.com/file",
		"https://objects.githubusercontent.com/file",
	}

	for _, address := range valid {
		u, err := url.Parse(address)

		if err != nil {
			t.Fatal(err)
		}

		if err := releaseHTTPSURL(u); err != nil {
			t.Fatal(err)
		}
	}

	invalid := []string{
		"http://github.com/test",
		"https://github.com.evil.example/file",
		"https://127.0.0.1/file",
		"https://github.com:8443/file",
		"https://user@github.com/file",
		"https://github.com/file#fragment",
	}

	for _, address := range invalid {
		u, err := url.Parse(address)

		if err != nil {
			t.Fatal(err)
		}

		if err := releaseHTTPSURL(u); err == nil {
			t.Fatal("unsafe URL accepted")
		}
	}
}

func TestReleaseAcquireRepository(t *testing.T) {
	base, err := githubReleaseBase(
		"example", "NetBridgePro", "v.1.0.1",
	)

	if err != nil ||
		base != "https://github.com/example/NetBridgePro/releases/download/v.1.0.1" {
		t.Fatal("incorrect release URL")
	}

	for _, value := range []string{
		"../other", "repo/name", "repo?test",
	} {
		if _, err := githubReleaseBase(
			"example", value, "v.1.0.1",
		); err == nil {
			t.Fatal("invalid repository accepted")
		}
	}
}

type releaseAcquireTransport func(
	*http.Request,
) (*http.Response, error)

func (f releaseAcquireTransport) RoundTrip(
	request *http.Request,
) (*http.Response, error) {
	return f(request)
}

func TestReleaseAcquireHTTP(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		size     int64
		encoding string
		valid    bool
	}{
		{"valid", 200, "test", 4, "", true},
		{"unknown-length", 200, "test", -1, "", true},
		{"oversized", 200, "123456789", 9, "", false},
		{"stream-oversized", 200, "123456789", -1, "", false},
		{"truncated", 200, "test", 8, "", false},
		{"not-found", 404, "test", 4, "", false},
		{"compressed", 200, "test", 4, "gzip", false},
		{"empty", 200, "", 0, "", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client := &http.Client{
				Transport: releaseAcquireTransport(
					func(r *http.Request) (*http.Response, error) {
						header := make(http.Header)

						if c.encoding != "" {
							header.Set(
								"Content-Encoding",
								c.encoding,
							)
						}

						return &http.Response{
							StatusCode:    c.status,
							Header:        header,
							ContentLength: c.size,
							Body: io.NopCloser(
								strings.NewReader(c.body),
							),
							Request: r,
						}, nil
					},
				),
			}

			_, err := readHTTPReleaseAsset(
				context.Background(),
				client,
				"https://github.com/test/asset",
				8,
			)

			if (err == nil) != c.valid {
				t.Fatal("unexpected HTTP validation result")
			}
		})
	}
}

func TestReleaseAcquireRedirect(t *testing.T) {
	client := releaseHTTPClient()

	safe, _ := http.NewRequest(
		http.MethodGet,
		"https://release-assets.githubusercontent.com/file",
		nil,
	)

	unsafe, _ := http.NewRequest(
		http.MethodGet,
		"https://evil.example/file",
		nil,
	)

	if err := client.CheckRedirect(
		safe, nil,
	); err != nil {
		t.Fatal(err)
	}

	if err := client.CheckRedirect(
		unsafe, nil,
	); err == nil {
		t.Fatal("unsafe redirect accepted")
	}

	if err := client.CheckRedirect(
		safe, make([]*http.Request, 5),
	); err == nil {
		t.Fatal("redirect limit ignored")
	}
}
