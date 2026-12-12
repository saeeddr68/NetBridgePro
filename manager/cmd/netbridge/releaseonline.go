package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var releaseRepoPattern = regexp.MustCompile(
	`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`,
)

func releaseHTTPSURL(u *url.URL) error {
	if u == nil ||
		u.Scheme != "https" ||
		u.User != nil ||
		u.Fragment != "" ||
		u.Port() != "" {
		return fmt.Errorf("invalid release URL")
	}

	switch strings.ToLower(u.Hostname()) {
	case "github.com",
		"release-assets.githubusercontent.com",
		"objects.githubusercontent.com":
		return nil
	}

	return fmt.Errorf("untrusted release host")
}

func releaseHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  20 * time.Second,
		IdleConnTimeout:        30 * time.Second,
		MaxIdleConns:           4,
		MaxConnsPerHost:        2,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 64 * 1024,
	}

	return &http.Client{
		Transport: transport,
		Timeout:   3 * time.Minute,
		CheckRedirect: func(
			request *http.Request,
			previous []*http.Request,
		) error {
			if len(previous) >= 5 {
				return fmt.Errorf("too many release redirects")
			}

			return releaseHTTPSURL(request.URL)
		},
	}
}

func githubReleaseBase(
	owner, repository, tag string,
) (string, error) {
	if !releaseRepoPattern.MatchString(owner) ||
		!releaseRepoPattern.MatchString(repository) {
		return "", fmt.Errorf("invalid repository identity")
	}

	if !strings.HasPrefix(tag, "v.") {
		return "", fmt.Errorf("invalid release tag")
	}

	if _, err := releaseVersionParts(
		strings.TrimPrefix(tag, "v."),
	); err != nil {
		return "", err
	}

	return "https://github.com/" +
		owner + "/" + repository +
		"/releases/download/" + tag, nil
}

func readHTTPReleaseAsset(
	ctx context.Context,
	client *http.Client,
	address string,
	limit int64,
) ([]byte, error) {
	if client == nil ||
		limit < 1 ||
		limit > releaseArtifactLimit {
		return nil, fmt.Errorf("invalid HTTP asset request")
	}

	request, err := http.NewRequestWithContext(
		ctx, http.MethodGet, address, nil,
	)

	if err != nil {
		return nil, err
	}

	if err := releaseHTTPSURL(request.URL); err != nil {
		return nil, err
	}

	request.Header.Set(
		"User-Agent", "NetBridge-Pro-Updater",
	)

	request.Header.Set(
		"Accept-Encoding", "identity",
	)

	response, err := client.Do(request)

	if err != nil {
		return nil, fmt.Errorf("release download failed")
	}

	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(
			"release HTTP status: %d",
			response.StatusCode,
		)
	}

	if response.Request == nil {
		return nil, fmt.Errorf("missing response request")
	}

	if err := releaseHTTPSURL(
		response.Request.URL,
	); err != nil {
		return nil, err
	}

	encoding := response.Header.Get("Content-Encoding")

	if encoding != "" && encoding != "identity" {
		return nil, fmt.Errorf("unexpected asset encoding")
	}

	if response.ContentLength > limit ||
		response.ContentLength == 0 {
		return nil, fmt.Errorf("invalid HTTP asset size")
	}

	data, err := readBoundedReleaseAsset(
		response.Body, limit,
	)

	if err != nil {
		return nil, err
	}

	if response.ContentLength >= 0 &&
		int64(len(data)) != response.ContentLength {
		return nil, fmt.Errorf("incomplete HTTP asset")
	}

	return data, nil
}

func onlineReleaseReader(
	owner, repository, tag string,
) (releaseAssetReader, error) {
	base, err := githubReleaseBase(
		owner, repository, tag,
	)

	if err != nil {
		return nil, err
	}

	client := releaseHTTPClient()

	return func(
		ctx context.Context,
		name string,
		limit int64,
	) ([]byte, error) {
		if !validReleaseAssetName(name) {
			return nil, fmt.Errorf("invalid asset filename")
		}

		return readHTTPReleaseAsset(
			ctx, client,
			base+"/"+name,
			limit,
		)
	}, nil
}
