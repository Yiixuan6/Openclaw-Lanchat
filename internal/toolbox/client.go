package toolbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const DefaultSocketPath = "/run/pdf-toolbox/pdf-toolbox.sock"

var allowedOperations = map[string]struct{}{
	"doc-to-docx":      {},
	"docx-to-pdf":      {},
	"file-to-markdown": {},
}

type Client struct {
	httpClient *http.Client
}

func NewClient(socketPath string) (*Client, error) {
	socketPath = strings.TrimSpace(socketPath)
	if socketPath == "" {
		return nil, errors.New("toolbox Unix socket path is required")
	}
	transport := &http.Transport{
		DisableCompression:    true,
		DisableKeepAlives:     false,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: 3 * time.Minute,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			dialer := net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
			return dialer.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   5 * time.Minute,
		},
	}, nil
}

func (client *Client) Health(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://toolbox/health", nil)
	if err != nil {
		return err
	}
	response, err := client.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("toolbox health returned HTTP %d", response.StatusCode)
	}
	return nil
}

func (client *Client) Convert(
	ctx context.Context,
	operation string,
	contentType string,
	contentLength int64,
	body io.Reader,
) (*http.Response, error) {
	if _, ok := allowedOperations[operation]; !ok {
		return nil, errors.New("unsupported toolbox operation")
	}
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		"http://toolbox/convert/"+operation,
		body,
	)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("X-LAN-Chat-Worker-Request", "1")
	request.ContentLength = contentLength
	return client.httpClient.Do(request)
}
